package observability

import (
	"context"
	"fmt"
	"sync"
	"time"
)

// TrendPoint is one fixed-width bucket of observed query volume and latency.
type TrendPoint struct {
	Time             time.Time `json:"time"`
	Queries          int64     `json:"queries"`
	AverageLatencyMS float64   `json:"average_latency_ms"`
	P50LatencyMS     float64   `json:"p50_latency_ms"`
	P95LatencyMS     float64   `json:"p95_latency_ms"`
	P99LatencyMS     float64   `json:"p99_latency_ms"`
	Local            int64     `json:"local"`
	Cache            int64     `json:"cache"`
	Upstream         int64     `json:"upstream"`
	NXDomain         int64     `json:"nxdomain"`
	Failures         int64     `json:"failures"`
}

// WindowStats summarizes every query answered inside one time window.
type WindowStats struct {
	Queries              int64   `json:"queries"`
	Local                int64   `json:"local"`
	Cache                int64   `json:"cache"`
	Upstream             int64   `json:"upstream"`
	NXDomain             int64   `json:"nxdomain"`
	Failures             int64   `json:"failures"`
	AverageLatencyMS     float64 `json:"average_latency_ms"`
	P50LatencyMS         float64 `json:"p50_latency_ms"`
	P95LatencyMS         float64 `json:"p95_latency_ms"`
	P99LatencyMS         float64 `json:"p99_latency_ms"`
	LocalAvgLatencyMS    float64 `json:"local_avg_latency_ms"`
	CacheAvgLatencyMS    float64 `json:"cache_avg_latency_ms"`
	UpstreamAvgLatencyMS float64 `json:"upstream_avg_latency_ms"`
}

// Overview is everything the dashboard needs for one window: totals for the
// window, totals for the equally long window before it, and the chart series.
type Overview struct {
	Window        string       `json:"window"`
	BucketSeconds int          `json:"bucket_seconds"`
	Start         time.Time    `json:"start"`
	End           time.Time    `json:"end"`
	Current       WindowStats  `json:"current"`
	Previous      WindowStats  `json:"previous"`
	Series        []TrendPoint `json:"series"`
}

// trendWindow describes one selectable chart span.
type trendWindow struct {
	buckets int
	width   time.Duration
}

// trendWindows are the windows the API accepts. Every window reads at most a
// few thousand pre-aggregated minute rows, however many queries were logged.
var trendWindows = map[string]trendWindow{
	"1h":  {buckets: 60, width: time.Minute},
	"6h":  {buckets: 72, width: 5 * time.Minute},
	"24h": {buckets: 96, width: 15 * time.Minute},
	"7d":  {buckets: 84, width: 2 * time.Hour},
	"30d": {buckets: 120, width: 6 * time.Hour},
}

// TrendWindows lists the supported trend window names in stable order.
func TrendWindows() []string {
	return []string{"1h", "6h", "24h", "7d", "30d"}
}

// TrendBucketSeconds returns the bucket width of a trend window in seconds.
func TrendBucketSeconds(window string) int {
	if span, ok := trendWindows[window]; ok {
		return int(span.width.Seconds())
	}
	return int(trendWindows["1h"].width.Seconds())
}

// TrendSpan converts a window name to its duration; ok is false when unknown.
func TrendSpan(window string) (time.Duration, bool) {
	span, ok := trendWindows[window]
	if !ok {
		return 0, false
	}
	return time.Duration(span.buckets) * span.width, true
}

type cachedOverview struct {
	overview Overview
	end      int64
	expires  time.Time
}

type overviewCache struct {
	mu      sync.Mutex
	entries map[string]cachedOverview
}

// overviewTTL scales the cache lifetime with the bucket width: the one-hour
// window is always live, month-long windows are recomputed twice a minute.
func overviewTTL(width time.Duration) time.Duration {
	if width <= time.Minute {
		return 0
	}
	return min(width/60, 30*time.Second)
}

func point(at time.Time, b *Bucket) TrendPoint {
	p := TrendPoint{
		Time: at, Queries: b.Queries, Local: b.Local, Cache: b.Cache, Upstream: b.Upstream,
		NXDomain: b.NXDomain, Failures: b.Failures,
	}
	if b.Queries > 0 {
		p.AverageLatencyMS = b.LatencyMS / float64(b.Queries)
		p.P50LatencyMS = b.Percentile(0.50)
		p.P95LatencyMS = b.Percentile(0.95)
		p.P99LatencyMS = b.Percentile(0.99)
	}
	return p
}

func stats(b *Bucket) WindowStats {
	s := WindowStats{
		Queries: b.Queries, Local: b.Local, Cache: b.Cache, Upstream: b.Upstream,
		NXDomain: b.NXDomain, Failures: b.Failures,
	}
	if b.Queries > 0 {
		s.AverageLatencyMS = b.LatencyMS / float64(b.Queries)
		s.P50LatencyMS = b.Percentile(0.50)
		s.P95LatencyMS = b.Percentile(0.95)
		s.P99LatencyMS = b.Percentile(0.99)
	}
	if b.Local > 0 {
		s.LocalAvgLatencyMS = b.LocalMS / float64(b.Local)
	}
	if b.Cache > 0 {
		s.CacheAvgLatencyMS = b.CacheMS / float64(b.Cache)
	}
	if b.Upstream > 0 {
		s.UpstreamAvgLatencyMS = b.UpstreamMS / float64(b.Upstream)
	}
	return s
}

// Overview returns the window's chart series plus totals for it and for the
// preceding window of the same length, all read from minute rollups.
func (c *Collector) Overview(ctx context.Context, now time.Time, window string) (Overview, error) {
	span, ok := trendWindows[window]
	if !ok {
		return Overview{}, fmt.Errorf("unknown trend window %q", window)
	}
	width := int64(span.width / time.Minute)
	// The grid ends with the still-open bucket so fresh traffic is visible.
	end := (now.Unix()/60/width + 1) * width
	start := end - width*int64(span.buckets)
	ttl := overviewTTL(span.width)
	if ttl > 0 {
		c.overviews.mu.Lock()
		cached, found := c.overviews.entries[window]
		c.overviews.mu.Unlock()
		if found && cached.end == end && time.Now().Before(cached.expires) {
			return cached.overview, nil
		}
	}
	buckets, err := c.aggregate(ctx, start, width, span.buckets)
	if err != nil {
		return Overview{}, err
	}
	// Totals compare the trailing window with the one before it at minute
	// resolution, so both cover exactly the same amount of time.
	total := width * int64(span.buckets)
	last := now.Unix()/60 + 1
	totals, err := c.aggregate(ctx, last-2*total, total, 2)
	if err != nil {
		return Overview{}, err
	}
	overview := Overview{
		Window:        window,
		BucketSeconds: int(span.width.Seconds()),
		Start:         time.Unix((last-total)*60, 0).UTC(),
		End:           now.UTC(),
		Previous:      stats(&totals[0]),
		Current:       stats(&totals[1]),
		Series:        make([]TrendPoint, span.buckets),
	}
	for i := range buckets {
		overview.Series[i] = point(time.Unix((start+int64(i)*width)*60, 0).UTC(), &buckets[i])
	}
	if ttl > 0 {
		c.overviews.mu.Lock()
		if c.overviews.entries == nil {
			c.overviews.entries = make(map[string]cachedOverview)
		}
		c.overviews.entries[window] = cachedOverview{overview: overview, end: end, expires: time.Now().Add(ttl)}
		c.overviews.mu.Unlock()
	}
	return overview, nil
}

// Trend returns a window of fixed-width buckets, including empty intervals.
// The newest bucket is still open, so fresh traffic appears within one flush.
func (c *Collector) Trend(ctx context.Context, now time.Time, window string) ([]TrendPoint, error) {
	overview, err := c.Overview(ctx, now, window)
	if err != nil {
		return nil, err
	}
	return overview.Series, nil
}
