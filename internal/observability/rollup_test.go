package observability

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestPercentileInterpolatesInsideHistogramBuckets(t *testing.T) {
	var b Bucket
	for range 90 {
		b.add(Event{DurationMS: 0.07, Source: "local", Rcode: "NOERROR"}) // (0.05, 0.1]
	}
	for range 10 {
		b.add(Event{DurationMS: 30, Source: "upstream", Rcode: "NOERROR"}) // (25, 50]
	}
	if p50 := b.Percentile(0.5); p50 <= 0.05 || p50 > 0.1 {
		t.Fatalf("p50 %v outside its bucket", p50)
	}
	if p95 := b.Percentile(0.95); math.Abs(p95-37.5) > 0.01 {
		t.Fatalf("p95 %v, want the middle of the 25-50ms bucket", p95)
	}
	if empty := (&Bucket{}).Percentile(0.99); empty != 0 {
		t.Fatalf("empty bucket percentile %v", empty)
	}
	var slow Bucket
	slow.add(Event{DurationMS: 60_000})
	if p99 := slow.Percentile(0.99); p99 != 5000 {
		t.Fatalf("unbounded bucket should report the last bound, got %v", p99)
	}
}

func TestOverviewComparesWindowWithThePreviousOne(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queries.sqlite")
	now := time.Now().UTC()
	var events []Event
	for i := range 40 { // previous hour: 40 queries, all upstream
		events = append(events, Event{Time: now.Add(-110*time.Minute + time.Duration(i)*time.Second), Name: "old.test.", Source: "upstream", Rcode: "NOERROR", DurationMS: 8})
	}
	for i := range 100 { // current hour: 100 queries with failures mixed in
		e := Event{Time: now.Add(-30*time.Minute + time.Duration(i)*time.Second), Name: "new.test.", Source: "local", Rcode: "NOERROR", DurationMS: 0.07}
		switch {
		case i%10 == 0:
			e.Source, e.Rcode, e.DurationMS = "upstream", "NXDOMAIN", 4
		case i%25 == 1:
			e.Source, e.Rcode, e.DurationMS = "error", "SERVFAIL", 2000
		case i%4 == 2:
			e.Source, e.DurationMS = "cache", 0.2
		}
		events = append(events, e)
	}
	c := persistFlushes(t, path, events)
	overview, err := c.Overview(context.Background(), now, "1h")
	if err != nil {
		t.Fatal(err)
	}
	current, previous := overview.Current, overview.Previous
	if current.Queries != 100 || previous.Queries != 40 {
		t.Fatalf("window totals: current %d, previous %d", current.Queries, previous.Queries)
	}
	if current.NXDomain != 10 || current.Failures != 4 || current.Local+current.Cache+current.Upstream != 96 {
		t.Fatalf("unexpected current split: %+v", current)
	}
	if previous.Upstream != 40 || math.Abs(previous.UpstreamAvgLatencyMS-8) > 0.001 {
		t.Fatalf("unexpected previous window: %+v", previous)
	}
	if current.P50LatencyMS > 0.25 || current.P99LatencyMS < 1000 {
		t.Fatalf("percentiles do not reflect the distribution: %+v", current)
	}
	if len(overview.Series) != 60 || overview.BucketSeconds != 60 {
		t.Fatalf("unexpected series shape: %d x %ds", len(overview.Series), overview.BucketSeconds)
	}
	var charted, failures int64
	for _, p := range overview.Series {
		charted += p.Queries
		failures += p.Failures
	}
	if charted != 100 || failures != 4 {
		t.Fatalf("series disagrees with totals: %d queries, %d failures", charted, failures)
	}
}

// Databases written before rollups existed must be upgraded in place: the
// epoch index is built, the superseded time index dropped, and the dashboard
// immediately reflects the existing history.
func TestOpenUpgradesLegacyHistory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queries.sqlite")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"CREATE TABLE queries(id INTEGER PRIMARY KEY AUTOINCREMENT, time TEXT NOT NULL, name TEXT NOT NULL, type TEXT NOT NULL, client TEXT NOT NULL, source TEXT NOT NULL, rcode TEXT NOT NULL, duration_ms REAL NOT NULL)",
		"CREATE INDEX queries_time ON queries(time DESC)",
	} {
		if _, err := legacy.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now().UTC()
	for i := range 30 {
		source, rcode, duration := "local", "NOERROR", 0.08
		if i%3 == 0 {
			source, rcode, duration = "upstream", "NXDOMAIN", 12.0
		}
		at := now.Add(-20*time.Minute + time.Duration(i)*time.Second)
		if _, err := legacy.Exec("INSERT INTO queries(time,name,type,client,source,rcode,duration_ms) VALUES(?,?,?,?,?,?,?)",
			at.Format(time.RFC3339Nano), "legacy.test.", "A", "10.0.0.1", source, rcode, duration); err != nil {
			t.Fatal(err)
		}
	}
	legacy.Close()

	c, err := Open(path, 16, 7, 100000)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(context.Background())
	overview, err := c.Overview(context.Background(), now, "1h")
	if err != nil {
		t.Fatal(err)
	}
	if overview.Current.Queries != 30 || overview.Current.NXDomain != 10 || overview.Current.Local != 20 {
		t.Fatalf("backfilled rollups disagree with history: %+v", overview.Current)
	}
	if overview.Current.P95LatencyMS < 10 || overview.Current.P95LatencyMS > 25 {
		t.Fatalf("backfilled histogram misplaced the 12ms samples: p95 %v", overview.Current.P95LatencyMS)
	}
	indexes := map[string]bool{}
	rows, err := c.dbRead.Query("SELECT name FROM sqlite_master WHERE type='index' AND tbl_name='queries'")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		indexes[name] = true
	}
	if !indexes["queries_epoch"] || indexes["queries_time"] {
		t.Fatalf("unexpected indexes after upgrade: %v", indexes)
	}
	events, _, err := c.Search(context.Background(), QueryFilter{Since: now.Add(-time.Hour), Limit: 100})
	if err != nil || len(events) != 30 {
		t.Fatalf("legacy rows not searchable by window: %d %v", len(events), err)
	}
}

// Pruning trims the raw log to its row budget and retention without touching
// the rollups, so charts keep history the raw log no longer holds.
func TestPruneKeepsBudgetAndPreservesRollups(t *testing.T) {
	path := filepath.Join(t.TempDir(), "queries.sqlite")
	now := time.Now().UTC()
	var events []Event
	for i := range 20 { // older than the one-day retention
		events = append(events, Event{Time: now.Add(-30*time.Hour + time.Duration(i)*time.Second), Name: "expired.test.", Source: "local", Rcode: "NOERROR", DurationMS: 1})
	}
	for i := range 80 {
		events = append(events, Event{Time: now.Add(-10*time.Minute + time.Duration(i)*time.Second), Name: "recent.test.", Source: "local", Rcode: "NOERROR", DurationMS: 1})
	}
	c, err := Open(path, 16, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range events {
		c.Record(e)
	}
	if err := c.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	c, err = Open(path, 16, 1, 50)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(context.Background())
	ctx := context.Background()
	var interleaved int
	c.prune(now, func() { interleaved++ })
	total, err := c.Count(ctx, QueryFilter{})
	if err != nil || total != 50 {
		t.Fatalf("row budget not enforced: %d rows %v", total, err)
	}
	expired, _ := c.Count(ctx, QueryFilter{Name: "expired"})
	if expired != 0 || interleaved == 0 {
		t.Fatalf("expired rows left: %d (flush hook ran %d times)", expired, interleaved)
	}
	if stats := c.StorageStats(ctx); stats.Rows != 50 || stats.Oldest == nil || stats.SizeBytes == 0 || !stats.Persistent {
		t.Fatalf("unexpected storage stats: %+v", stats)
	}
	overview, err := c.Overview(ctx, now, "24h")
	if err != nil {
		t.Fatal(err)
	}
	if overview.Current.Queries != 80 || overview.Previous.Queries != 20 {
		t.Fatalf("rollups lost history the raw log pruned: current %d previous %d", overview.Current.Queries, overview.Previous.Queries)
	}
}

func TestRankingsReportProblemsUniquesAndLocalUsage(t *testing.T) {
	now := time.Now().UTC()
	at := func(i int) time.Time { return now.Add(-10*time.Minute + time.Duration(i)*time.Second) }
	events := []Event{
		{Time: at(0), Name: "api.corp.test.", Type: "A", Client: "10.0.0.1", Source: "local", Rcode: "NOERROR"},
		{Time: at(1), Name: "api.corp.test.", Type: "A", Client: "10.0.0.2", Source: "local", Rcode: "NOERROR"},
		{Time: at(2), Name: "api.corp.test.", Type: "AAAA", Client: "10.0.0.1", Source: "upstream", Rcode: "NXDOMAIN"},
		{Time: at(3), Name: "gone.corp.test.", Type: "A", Client: "10.0.0.1", Source: "upstream", Rcode: "NXDOMAIN"},
		{Time: at(4), Name: "gone.corp.test.", Type: "A", Client: "10.0.0.3", Source: "upstream", Rcode: "NXDOMAIN"},
		{Time: at(5), Name: "flaky.example.", Type: "A", Client: "10.0.0.3", Source: "error", Rcode: "SERVFAIL"},
		{Time: at(6), Name: "db.corp.test.", Type: "A", Client: "10.0.0.3", Source: "local", Rcode: "NOERROR"},
	}
	ring := New(32)
	for _, e := range events {
		ring.Record(e)
	}
	stored := persistFlushes(t, filepath.Join(t.TempDir(), "queries.sqlite"), events)
	for name, c := range map[string]*Collector{"ring": ring, "sqlite": stored} {
		tops, err := c.WindowTops("1h", 10)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if tops.Queries != 7 || tops.UniqueDomains != 4 || tops.UniqueClients != 3 {
			t.Fatalf("%s: unexpected totals: %+v", name, tops)
		}
		if len(tops.Problems) != 3 || tops.Problems[0] != (ProblemEntry{Name: "gone.corp.test.", Rcode: "NXDOMAIN", Count: 2}) {
			t.Fatalf("%s: unexpected problem ranking: %+v", name, tops.Problems)
		}
		usage, err := c.WindowUsage("1h")
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(usage.Names) != 2 || usage.Names["api.corp.test."].Count != 2 || usage.Names["db.corp.test."].Count != 1 {
			t.Fatalf("%s: unexpected local usage: %+v", name, usage.Names)
		}
		if last := usage.Names["api.corp.test."].LastSeen; last.Unix() != at(1).Unix() {
			t.Fatalf("%s: last seen %v, want %v", name, last, at(1))
		}
		failed, _, err := c.Search(context.Background(), QueryFilter{Rcode: "!NOERROR", Limit: 50})
		if err != nil || len(failed) != 4 {
			t.Fatalf("%s: negated rcode filter returned %d rows: %v", name, len(failed), err)
		}
	}
	if stored.dbRead != nil {
		tops, _ := stored.WindowTops("1h", 10)
		if tops.CoveredSince == nil || tops.CoveredSince.Unix() != at(0).Unix() {
			t.Fatalf("coverage start not reported: %v", tops.CoveredSince)
		}
	}
}

func TestSWRCacheServesStaleWhileOneRefreshRuns(t *testing.T) {
	var cache swrCache[int]
	var calls atomic.Int32
	release := make(chan struct{})
	compute := func() (int, error) {
		n := int(calls.Add(1))
		if n > 1 {
			<-release
		}
		return n, nil
	}
	ttl := 40 * time.Millisecond
	if v, _ := cache.get("k", ttl, compute); v != 1 {
		t.Fatalf("first value %d", v)
	}
	if v, _ := cache.get("k", ttl, compute); v != 1 || calls.Load() != 1 {
		t.Fatal("fresh entry was recomputed")
	}
	time.Sleep(ttl + 10*time.Millisecond)
	for range 5 { // stale: served instantly, and only one refresh is started
		if v, _ := cache.get("k", ttl, compute); v != 1 {
			t.Fatalf("stale read returned %d", v)
		}
	}
	close(release)
	deadline := time.Now().Add(2 * time.Second)
	for {
		if v, _ := cache.get("k", time.Hour, compute); v == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("refresh never replaced the stale value")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if calls.Load() != 2 {
		t.Fatalf("expected exactly one background refresh, saw %d computations", calls.Load())
	}
	if _, err := cache.get("failing", ttl, func() (int, error) { return 0, errors.New("boom") }); err == nil {
		t.Fatal("compute error was swallowed")
	}
}
