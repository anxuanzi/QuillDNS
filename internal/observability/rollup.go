package observability

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

// Per-minute rollups keep dashboard reads proportional to the number of
// minutes charted instead of the number of queries logged. They hold counts
// and latency distributions only — no names or client addresses — so they can
// outlive the raw query log's retention and row budget.

// rollupBoundsMS are the finite latency histogram bounds in milliseconds; the
// last, unbounded bucket is implicit. Sub-millisecond bounds keep percentiles
// meaningful for local and cached answers.
var rollupBoundsMS = [...]float64{0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10, 25, 50, 100, 250, 500, 1000, 2500, 5000}

const rollupBuckets = len(rollupBoundsMS) + 1

// rollupRetention bounds how long minute rollups are kept. The widest
// dashboard window is 30 days and is compared against the 30 days before it.
const rollupRetention = 90 * 24 * time.Hour

// Bucket aggregates every query observed in one span of time.
type Bucket struct {
	Queries    int64
	Local      int64
	Cache      int64
	Upstream   int64
	NXDomain   int64
	Failures   int64
	LatencyMS  float64
	LocalMS    float64
	CacheMS    float64
	UpstreamMS float64
	Hist       [rollupBuckets]int64
}

func histogramIndex(durationMS float64) int {
	for i, bound := range rollupBoundsMS {
		if durationMS <= bound {
			return i
		}
	}
	return rollupBuckets - 1
}

func (b *Bucket) add(e Event) {
	b.Queries++
	b.LatencyMS += e.DurationMS
	switch e.Source {
	case "local":
		b.Local++
		b.LocalMS += e.DurationMS
	case "cache":
		b.Cache++
		b.CacheMS += e.DurationMS
	case "upstream":
		b.Upstream++
		b.UpstreamMS += e.DurationMS
	}
	if e.Rcode == "NXDOMAIN" {
		b.NXDomain++
	} else if e.Rcode != "NOERROR" {
		b.Failures++
	}
	b.Hist[histogramIndex(e.DurationMS)]++
}

func (b *Bucket) merge(o *Bucket) {
	b.Queries += o.Queries
	b.Local += o.Local
	b.Cache += o.Cache
	b.Upstream += o.Upstream
	b.NXDomain += o.NXDomain
	b.Failures += o.Failures
	b.LatencyMS += o.LatencyMS
	b.LocalMS += o.LocalMS
	b.CacheMS += o.CacheMS
	b.UpstreamMS += o.UpstreamMS
	for i := range b.Hist {
		b.Hist[i] += o.Hist[i]
	}
}

// Percentile estimates a latency quantile (0 < q <= 1) by linear
// interpolation inside the histogram bucket holding the target rank.
func (b *Bucket) Percentile(q float64) float64 {
	var total int64
	for _, count := range b.Hist {
		total += count
	}
	if total == 0 {
		return 0
	}
	rank := q * float64(total)
	var seen float64
	for i, count := range b.Hist {
		if count == 0 {
			continue
		}
		if seen+float64(count) >= rank {
			if i == rollupBuckets-1 {
				return rollupBoundsMS[len(rollupBoundsMS)-1]
			}
			lower := 0.0
			if i > 0 {
				lower = rollupBoundsMS[i-1]
			}
			return lower + (rollupBoundsMS[i]-lower)*(rank-seen)/float64(count)
		}
		seen += float64(count)
	}
	return rollupBoundsMS[len(rollupBoundsMS)-1]
}

// rollupColumns lists the aggregate columns in the order Bucket scans them.
var rollupColumns = func() []string {
	columns := []string{"queries", "local", "cache", "upstream", "nxdomain", "failures", "latency_ms", "local_ms", "cache_ms", "upstream_ms"}
	for i := range rollupBuckets {
		columns = append(columns, fmt.Sprintf("h%d", i))
	}
	return columns
}()

func rollupSchema() string {
	var b strings.Builder
	b.WriteString("CREATE TABLE IF NOT EXISTS query_minutes(minute INTEGER PRIMARY KEY")
	for _, column := range rollupColumns {
		kind := "INTEGER"
		if strings.HasSuffix(column, "_ms") {
			kind = "REAL"
		}
		b.WriteString(", " + column + " " + kind + " NOT NULL DEFAULT 0")
	}
	b.WriteString(")")
	return b.String()
}

// rollupUpsertSQL adds one batch's per-minute counters to the stored row.
var rollupUpsertSQL = func() string {
	placeholders := strings.Repeat(",?", len(rollupColumns))
	updates := make([]string, len(rollupColumns))
	for i, column := range rollupColumns {
		updates[i] = column + "=" + column + "+excluded." + column
	}
	return "INSERT INTO query_minutes(minute," + strings.Join(rollupColumns, ",") + ") VALUES(?" + placeholders +
		") ON CONFLICT(minute) DO UPDATE SET " + strings.Join(updates, ",")
}()

func (b *Bucket) values() []any {
	out := []any{b.Queries, b.Local, b.Cache, b.Upstream, b.NXDomain, b.Failures, b.LatencyMS, b.LocalMS, b.CacheMS, b.UpstreamMS}
	for _, count := range b.Hist {
		out = append(out, count)
	}
	return out
}

func (b *Bucket) targets() []any {
	out := []any{&b.Queries, &b.Local, &b.Cache, &b.Upstream, &b.NXDomain, &b.Failures, &b.LatencyMS, &b.LocalMS, &b.CacheMS, &b.UpstreamMS}
	for i := range b.Hist {
		out = append(out, &b.Hist[i])
	}
	return out
}

// rollupBackfillSQL rebuilds minute rollups from the raw log, for databases
// written before rollups existed.
func rollupBackfillSQL() string {
	selects := []string{
		"COUNT(*)",
		"SUM(source='local')", "SUM(source='cache')", "SUM(source='upstream')",
		"SUM(rcode='NXDOMAIN')", "SUM(rcode<>'NOERROR' AND rcode<>'NXDOMAIN')",
		"SUM(duration_ms)",
		"SUM(CASE WHEN source='local' THEN duration_ms ELSE 0 END)",
		"SUM(CASE WHEN source='cache' THEN duration_ms ELSE 0 END)",
		"SUM(CASE WHEN source='upstream' THEN duration_ms ELSE 0 END)",
	}
	for i := range rollupBuckets {
		var condition string
		switch {
		case i == 0:
			condition = fmt.Sprintf("duration_ms <= %g", rollupBoundsMS[0])
		case i == rollupBuckets-1:
			condition = fmt.Sprintf("duration_ms > %g", rollupBoundsMS[i-1])
		default:
			condition = fmt.Sprintf("duration_ms > %g AND duration_ms <= %g", rollupBoundsMS[i-1], rollupBoundsMS[i])
		}
		selects = append(selects, "SUM("+condition+")")
	}
	return "INSERT INTO query_minutes(minute," + strings.Join(rollupColumns, ",") + ") SELECT epoch/60," +
		strings.Join(selects, ",") + " FROM queries WHERE epoch IS NOT NULL GROUP BY epoch/60"
}

// initRollups creates the rollup table and, once, derives it from history
// that predates it. It reports whether a backfill ran.
func initRollups(db *sql.DB) (bool, error) {
	if _, err := db.Exec(rollupSchema()); err != nil {
		return false, err
	}
	var rollups, events int
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM query_minutes), EXISTS(SELECT 1 FROM queries)").Scan(&rollups, &events); err != nil {
		return false, err
	}
	if rollups == 1 || events == 0 {
		return false, nil
	}
	if _, err := db.Exec(rollupBackfillSQL()); err != nil {
		return false, fmt.Errorf("backfill query rollups: %w", err)
	}
	return true, nil
}

// writeRollups folds one flushed batch into its minute rows inside the same
// transaction as the raw inserts, so the two can never disagree.
func writeRollups(tx *sql.Tx, batch []Event) error {
	minutes := make(map[int64]*Bucket)
	for _, e := range batch {
		minute := e.Time.Unix() / 60
		bucket := minutes[minute]
		if bucket == nil {
			bucket = &Bucket{}
			minutes[minute] = bucket
		}
		bucket.add(e)
	}
	stmt, err := tx.Prepare(rollupUpsertSQL)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for minute, bucket := range minutes {
		if _, err := stmt.Exec(append([]any{minute}, bucket.values()...)...); err != nil {
			return err
		}
	}
	return nil
}

// aggregate sums stored minutes into count consecutive groups of width
// minutes, the first starting at startMinute. Groups with no traffic are zero.
func (c *Collector) aggregate(ctx context.Context, startMinute, width int64, count int) ([]Bucket, error) {
	out := make([]Bucket, count)
	if c.dbRead == nil {
		for _, e := range c.Events(c.max) {
			index := (e.Time.Unix()/60 - startMinute) / width
			if e.Time.Unix()/60 < startMinute || index >= int64(count) {
				continue
			}
			out[index].add(e)
		}
		return out, nil
	}
	sums := make([]string, len(rollupColumns))
	for i, column := range rollupColumns {
		sums[i] = "SUM(" + column + ")"
	}
	rows, err := c.dbRead.QueryContext(ctx,
		"SELECT (minute - ?) / ? AS grp,"+strings.Join(sums, ",")+
			" FROM query_minutes WHERE minute >= ? AND minute < ? GROUP BY grp",
		startMinute, width, startMinute, startMinute+width*int64(count))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var group int64
		var bucket Bucket
		if err := rows.Scan(append([]any{&group}, bucket.targets()...)...); err != nil {
			return nil, err
		}
		if group >= 0 && group < int64(count) {
			out[group] = bucket
		}
	}
	return out, rows.Err()
}
