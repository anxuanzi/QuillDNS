package observability

import (
	"context"
	"database/sql"
	"time"
)

// SetRetention changes how long and how many raw log rows are kept, and
// enforces the new limits right away instead of at the next hourly pass.
func (c *Collector) SetRetention(retentionDays, maxRows int) {
	c.retention.Store(int64(time.Duration(max(retentionDays, 1)) * 24 * time.Hour))
	c.maxRows.Store(int64(max(maxRows, 1)))
	if c.pruneNow != nil {
		select {
		case c.pruneNow <- struct{}{}:
		default: // a pass is already pending
		}
	}
}

// PurgeResult reports what a manual purge removed.
type PurgeResult struct {
	Deleted int64 `json:"deleted"`
	// StatisticsCleared is set when the per-minute statistics behind the
	// dashboard were removed as well.
	StatisticsCleared bool `json:"statistics_cleared"`
	// Compacted is set when the database file was rewritten to give the freed
	// space back to the filesystem.
	Compacted bool `json:"compacted"`
}

// purgeChunk is how many row ids one purge statement covers. Each statement is
// its own transaction, so log flushes interleave with a long purge.
const purgeChunk = 100_000

// compactLivePages caps the amount of remaining data (in 4 KiB pages) a purge
// will rewrite to shrink the file; beyond it the rewrite would hold the write
// connection too long, and the freed pages are simply reused by new queries.
const compactLivePages = 65_536

// Purge removes logged queries on an operator's request. A zero before removes
// every query; otherwise only queries logged before it. statistics also
// removes the per-minute statistics for the same span, which empties the
// dashboard for it. Counters since process start are not affected.
func (c *Collector) Purge(ctx context.Context, before time.Time, statistics bool) (PurgeResult, error) {
	result := PurgeResult{}
	ringRemoved := c.purgeRing(before)
	if c.db == nil {
		result.Deleted = ringRemoved
		return result, nil
	}
	defer c.resetCaches()
	if before.IsZero() {
		deleted, err := c.db.ExecContext(ctx, "DELETE FROM queries")
		if err != nil {
			return result, err
		}
		result.Deleted, _ = deleted.RowsAffected()
	} else {
		// Row ids grow with time, so the cutoff is one id found through the
		// time index and the purge is a walk over id ranges.
		var first, cutoff sql.NullInt64
		if err := c.db.QueryRowContext(ctx, "SELECT (SELECT MIN(id) FROM queries), (SELECT id FROM queries WHERE epoch < ? ORDER BY epoch DESC, id DESC LIMIT 1)",
			before.Unix()).Scan(&first, &cutoff); err != nil {
			return result, err
		}
		for from := first.Int64; cutoff.Valid && from <= cutoff.Int64; from += purgeChunk {
			if err := ctx.Err(); err != nil {
				return result, err
			}
			deleted, err := c.db.ExecContext(ctx, "DELETE FROM queries WHERE id >= ? AND id < ? AND id <= ?", from, from+purgeChunk, cutoff.Int64)
			if err != nil {
				return result, err
			}
			count, _ := deleted.RowsAffected()
			result.Deleted += count
		}
	}
	if statistics {
		var err error
		if before.IsZero() {
			_, err = c.db.ExecContext(ctx, "DELETE FROM query_minutes")
		} else {
			_, err = c.db.ExecContext(ctx, "DELETE FROM query_minutes WHERE minute < ?", before.Unix()/60)
		}
		if err != nil {
			return result, err
		}
		result.StatisticsCleared = true
	}
	result.Compacted = c.compact()
	return result, nil
}

// compact returns freed pages to the filesystem when at least half the file
// is free and what remains is small enough to rewrite quickly.
func (c *Collector) compact() bool {
	var free, pages int64
	if err := c.db.QueryRow("SELECT (SELECT freelist_count FROM pragma_freelist_count), (SELECT page_count FROM pragma_page_count)").Scan(&free, &pages); err != nil {
		return false
	}
	compacted := false
	if free*2 >= pages && pages-free <= compactLivePages {
		if _, err := c.db.Exec("VACUUM"); err == nil {
			compacted = true
		}
	}
	_, _ = c.db.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	return compacted
}

// purgeRing drops matching events from the in-memory window and returns how
// many were removed. Lifetime counters are left alone.
func (c *Collector) purgeRing(before time.Time) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	count := c.next
	if c.full {
		count = c.max
	}
	kept := make([]Event, 0, count)
	if !before.IsZero() {
		// Oldest first, so the ring keeps its order when refilled.
		start := 0
		if c.full {
			start = c.next
		}
		for i := range count {
			if e := c.events[(start+i)%c.max]; !e.Time.Before(before) {
				kept = append(kept, e)
			}
		}
	}
	clear(c.events)
	copy(c.events, kept)
	c.next, c.full = len(kept)%c.max, len(kept) == c.max
	return int64(count - len(kept))
}

// resetCaches forgets every derived result so readers see the purge at once.
func (c *Collector) resetCaches() {
	c.countMu.Lock()
	c.countCache = nil
	c.countMu.Unlock()
	c.overviews.mu.Lock()
	c.overviews.entries = nil
	c.overviews.mu.Unlock()
	c.topsCache.reset()
	c.usageCache.reset()
}
