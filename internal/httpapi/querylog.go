package httpapi

import (
	"context"
	"net/http"
	"time"

	"github.com/anxuanzi/QuillDNS/internal/config"
	"github.com/anxuanzi/QuillDNS/internal/observability"
	"github.com/anxuanzi/QuillDNS/internal/settings"
)

// queryLogInfo is the stored query log as the settings page shows it: its
// size, the retention in force, where that retention comes from and the
// bounds a new one must respect.
type queryLogInfo struct {
	observability.StorageStats
	// RetentionSource is "console" when the retention was saved from the
	// console and "startup" when it comes from flags, environment or defaults.
	RetentionSource string                `json:"retention_source"`
	Startup         settings.LogRetention `json:"startup"`
	Limits          retentionLimits       `json:"limits"`
}

type retentionLimits struct {
	MinDays int `json:"min_days"`
	MaxDays int `json:"max_days"`
	MinRows int `json:"min_rows"`
	MaxRows int `json:"max_rows"`
}

func (a *API) queryLog(ctx context.Context) queryLogInfo {
	info := queryLogInfo{
		StorageStats:    a.Telemetry.StorageStats(ctx),
		RetentionSource: "startup",
		Startup:         a.Runtime.LogRetention,
		Limits: retentionLimits{
			MinDays: config.MinLogRetentionDays, MaxDays: config.MaxLogRetentionDays,
			MinRows: config.MinLogMaxRows, MaxRows: config.MaxLogMaxRows,
		},
	}
	if a.Settings != nil {
		if _, found, err := a.Settings.LogRetention(); err == nil && found {
			info.RetentionSource = "console"
		}
	}
	return info
}

// putRetention saves a query-log retention and applies it immediately: rows
// beyond the new limits are removed by a prune pass that starts right away.
func (a *API) putRetention(w http.ResponseWriter, r *http.Request) {
	if a.Settings == nil {
		problem(w, 503, "retention settings unavailable")
		return
	}
	var req settings.LogRetention
	if !decode(w, r, &req) {
		return
	}
	if err := settings.ValidateLogRetention(req); err != nil {
		problem(w, 400, err.Error())
		return
	}
	if err := a.Settings.SaveLogRetention(req); err != nil {
		problem(w, 500, "could not persist the retention")
		return
	}
	a.Telemetry.SetRetention(req.Days, req.MaxRows)
	respond(w, 200, a.queryLog(r.Context()))
}

// resetRetention forgets the saved retention and returns to the one the
// process was started with.
func (a *API) resetRetention(w http.ResponseWriter, r *http.Request) {
	if a.Settings == nil {
		problem(w, 503, "retention settings unavailable")
		return
	}
	if err := a.Settings.ClearLogRetention(); err != nil {
		problem(w, 500, "could not reset the retention")
		return
	}
	a.Telemetry.SetRetention(a.Runtime.LogRetention.Days, a.Runtime.LogRetention.MaxRows)
	respond(w, 200, a.queryLog(r.Context()))
}

// purgeTimeout bounds one manual purge. Tens of millions of rows delete in
// well under this; the server's default write timeout would cut it short.
const purgeTimeout = 10 * time.Minute

// purgeQueries removes logged queries on request: everything, or everything
// older than a number of days or a moment in time. It never touches records
// or settings.
func (a *API) purgeQueries(w http.ResponseWriter, r *http.Request) {
	var req struct {
		All           bool       `json:"all"`
		OlderThanDays *int       `json:"older_than_days"`
		Before        *time.Time `json:"before"`
		Statistics    bool       `json:"statistics"`
	}
	if !decode(w, r, &req) {
		return
	}
	chosen := 0
	for _, set := range []bool{req.All, req.OlderThanDays != nil, req.Before != nil} {
		if set {
			chosen++
		}
	}
	if chosen != 1 {
		problem(w, 400, "specify exactly one of all, older_than_days or before")
		return
	}
	var before time.Time
	switch {
	case req.OlderThanDays != nil:
		if *req.OlderThanDays < 1 || *req.OlderThanDays > config.MaxLogRetentionDays {
			problem(w, 400, "older_than_days must be between 1 and 365")
			return
		}
		before = time.Now().Add(-time.Duration(*req.OlderThanDays) * 24 * time.Hour)
	case req.Before != nil:
		if req.Before.IsZero() || req.Before.After(time.Now()) {
			problem(w, 400, "before must be a time in the past")
			return
		}
		before = *req.Before
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(purgeTimeout))
	ctx, cancel := context.WithTimeout(r.Context(), purgeTimeout)
	defer cancel()
	result, err := a.Telemetry.Purge(ctx, before, req.Statistics)
	if err != nil {
		problem(w, 500, "the query log could not be purged")
		return
	}
	respond(w, 200, map[string]any{
		"deleted":            result.Deleted,
		"statistics_cleared": result.StatisticsCleared,
		"compacted":          result.Compacted,
		"query_log":          a.queryLog(r.Context()),
	})
}
