package observability

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

// waitFor polls until check passes; the log worker flushes and prunes on its own clock.
func waitFor(t *testing.T, what string, check func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !check() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestPurgeBeforeRemovesOnlyOlderQueriesAndKeepsStatistics(t *testing.T) {
	now := time.Now().UTC()
	var events []Event
	for i := range 30 { // three days ago
		events = append(events, Event{Time: now.Add(-72*time.Hour + time.Duration(i)*time.Second), Name: "old.test.", Type: "A", Client: "10.0.0.1", Source: "upstream", Rcode: "NOERROR", DurationMS: 5})
	}
	for i := range 20 { // the last hour
		events = append(events, Event{Time: now.Add(-30*time.Minute + time.Duration(i)*time.Second), Name: "new.test.", Type: "A", Client: "10.0.0.2", Source: "local", Rcode: "NOERROR", DurationMS: 0.1})
	}
	c := persistFlushes(t, filepath.Join(t.TempDir(), "queries.sqlite"), events)
	ctx := context.Background()
	// Warm every cache the purge has to invalidate.
	if total, _ := c.Count(ctx, QueryFilter{}); total != 50 {
		t.Fatalf("seeded %d rows, want 50", total)
	}
	if overview, _ := c.Overview(ctx, now, "7d"); overview.Current.Queries != 50 {
		t.Fatalf("seeded statistics %d, want 50", overview.Current.Queries)
	}

	result, err := c.Purge(ctx, now.Add(-24*time.Hour), false)
	if err != nil || result.Deleted != 30 || result.StatisticsCleared {
		t.Fatalf("purge before: %+v %v", result, err)
	}
	if total, _ := c.Count(ctx, QueryFilter{}); total != 20 {
		t.Fatalf("%d rows left, want the 20 recent ones", total)
	}
	events, _, _ = c.Search(ctx, QueryFilter{Name: "old.test"})
	if len(events) != 0 {
		t.Fatalf("%d old queries survived the purge", len(events))
	}
	if overview, _ := c.Overview(ctx, now, "7d"); overview.Current.Queries != 50 {
		t.Fatalf("statistics changed to %d although they were to be kept", overview.Current.Queries)
	}

	result, err = c.Purge(ctx, now.Add(-24*time.Hour), true)
	if err != nil || result.Deleted != 0 || !result.StatisticsCleared {
		t.Fatalf("purge statistics: %+v %v", result, err)
	}
	if overview, _ := c.Overview(ctx, now, "7d"); overview.Current.Queries != 20 {
		t.Fatalf("statistics show %d queries, want the 20 recent ones", overview.Current.Queries)
	}
}

func TestPurgeEverythingEmptiesTheLogAndKeepsLogging(t *testing.T) {
	now := time.Now().UTC()
	c := persistFlushes(t, filepath.Join(t.TempDir(), "queries.sqlite"), seedEvents(5000, now))
	ctx := context.Background()
	c.Record(Event{Time: now, Name: "ring.test.", Type: "A", Client: "10.0.0.1", Source: "local", Rcode: "NOERROR"})
	waitFor(t, "the live event to be stored", func() bool { return c.StorageStats(ctx).Rows == 5001 })
	before := c.StorageStats(ctx).SizeBytes
	if data := c.StorageStats(ctx).DataBytes; data <= 0 || data > before {
		t.Fatalf("data size %d outside the file size %d", data, before)
	}

	result, err := c.Purge(ctx, time.Time{}, true)
	if err != nil || result.Deleted != 5001 || !result.StatisticsCleared || !result.Compacted {
		t.Fatalf("purge everything: %+v %v", result, err)
	}
	stats := c.StorageStats(ctx)
	if stats.Rows != 0 || stats.Oldest != nil {
		t.Fatalf("log not empty after purge: %+v", stats)
	}
	if stats.SizeBytes >= before/2 {
		t.Fatalf("file did not shrink: %d -> %d bytes", before, stats.SizeBytes)
	}
	if len(c.Events(0)) != 0 {
		t.Fatal("in-memory window still holds purged queries")
	}
	if overview, _ := c.Overview(ctx, now, "1h"); overview.Current.Queries != 0 {
		t.Fatalf("statistics still report %d queries", overview.Current.Queries)
	}
	// Lifetime counters describe the process, not the log, and are untouched.
	if c.Summary().Queries != 1 {
		t.Fatalf("lifetime counter changed: %d", c.Summary().Queries)
	}

	c.Record(Event{Time: time.Now().UTC(), Name: "after.test.", Type: "A", Client: "10.0.0.1", Source: "local", Rcode: "NOERROR"})
	waitFor(t, "logging to continue after the purge", func() bool { return c.StorageStats(ctx).Rows == 1 })
}

func TestSetRetentionIsEnforcedImmediately(t *testing.T) {
	now := time.Now().UTC()
	c := persistFlushes(t, filepath.Join(t.TempDir(), "queries.sqlite"), seedEvents(300, now))
	ctx := context.Background()
	if rows := c.StorageStats(ctx).Rows; rows != 300 {
		t.Fatalf("seeded %d rows", rows)
	}
	c.SetRetention(30, 40)
	waitFor(t, "the new row limit to be enforced", func() bool { return c.StorageStats(ctx).Rows == 40 })
	if stats := c.StorageStats(ctx); stats.RetentionDays != 30 || stats.MaxRows != 40 {
		t.Fatalf("retention not reported: %+v", stats)
	}
}

func TestPurgeWithoutDatabaseTrimsTheMemoryWindow(t *testing.T) {
	c := New(4)
	now := time.Now().UTC()
	for i := range 6 { // wraps the ring: events 2..5 remain
		c.Record(Event{Time: now.Add(time.Duration(i-5) * time.Hour), Name: itoa(i) + ".test."})
	}
	result, err := c.Purge(context.Background(), now.Add(-90*time.Minute), false)
	if err != nil || result.Deleted != 2 {
		t.Fatalf("ring purge: %+v %v", result, err)
	}
	events := c.Events(0)
	if len(events) != 2 || events[0].Name != "5.test." || events[1].Name != "4.test." {
		t.Fatalf("ring lost its order: %+v", events)
	}
	c.Record(Event{Time: now, Name: "6.test."})
	if events = c.Events(0); len(events) != 3 || events[0].Name != "6.test." {
		t.Fatalf("ring broken after purge: %+v", events)
	}
	if result, _ = c.Purge(context.Background(), time.Time{}, false); result.Deleted != 3 || len(c.Events(0)) != 0 {
		t.Fatalf("ring not emptied: %+v", result)
	}
}
