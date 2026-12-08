// Package httpapi exposes the management interface without implementing DNS rules.
package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/anxuanzi/QuillDNS/internal/buildinfo"
	"github.com/anxuanzi/QuillDNS/internal/dnsserver"
	"github.com/anxuanzi/QuillDNS/internal/observability"
	"github.com/anxuanzi/QuillDNS/internal/records"
	"github.com/anxuanzi/QuillDNS/internal/settings"
	"github.com/miekg/dns"
)

type API struct {
	Records   *records.Store
	DNS       *dnsserver.Server
	Telemetry *observability.Collector
	Settings  *settings.Store
	// Runtime describes how this process was started, for the settings page.
	// It must only ever hold values that are safe to show an administrator.
	Runtime Runtime

	started time.Time
}

// Runtime is the read-only process configuration surfaced by /api/v1/system.
type Runtime struct {
	DNSListen     string   `json:"dns_listen"`
	HTTPListen    string   `json:"http_listen"`
	AllowNetworks []string `json:"allow_networks"`
	DataPath      string   `json:"data_path"`
	AuthMode      string   `json:"auth_mode"`
	// LogRetention is the query-log retention the process was started with.
	// A retention saved from the console takes precedence over it.
	LogRetention settings.LogRetention `json:"log_retention"`
}

func (a *API) Handler() http.Handler {
	a.started = time.Now()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]any{"status": "ok", "version": buildinfo.Version})
	})
	mux.HandleFunc("GET /api/v1/records", func(w http.ResponseWriter, r *http.Request) {
		respond(w, 200, map[string]any{"data": a.Records.List()})
	})
	mux.HandleFunc("POST /api/v1/records", a.create)
	mux.HandleFunc("POST /api/v1/records/batch", a.batch)
	mux.HandleFunc("GET /api/v1/records/usage", a.recordUsage)
	mux.HandleFunc("PUT /api/v1/records/{id}", a.update)
	mux.HandleFunc("DELETE /api/v1/records/{id}", a.delete)
	mux.HandleFunc("GET /api/v1/metrics/summary", func(w http.ResponseWriter, r *http.Request) { respond(w, 200, a.Telemetry.Summary()) })
	mux.HandleFunc("GET /api/v1/metrics/overview", a.overview)
	mux.HandleFunc("GET /api/v1/metrics/trend", a.trend)
	mux.HandleFunc("GET /api/v1/metrics/tops", a.tops)
	mux.HandleFunc("GET /api/v1/metrics/resolver", a.resolverHealth)
	mux.HandleFunc("GET /api/v1/queries", a.queries)
	mux.HandleFunc("GET /api/v1/queries/export", a.exportQueries)
	mux.HandleFunc("POST /api/v1/queries/purge", a.purgeQueries)
	mux.HandleFunc("PUT /api/v1/queries/retention", a.putRetention)
	mux.HandleFunc("DELETE /api/v1/queries/retention", a.resetRetention)
	mux.HandleFunc("POST /api/v1/dns/resolve", a.lookup)
	mux.HandleFunc("POST /api/v1/cache/flush", a.flushCache)
	mux.HandleFunc("GET /api/v1/system", a.system)
	mux.HandleFunc("GET /api/v1/upstreams", a.getUpstreams)
	mux.HandleFunc("PUT /api/v1/upstreams", a.putUpstreams)
	mux.HandleFunc("GET /metrics", a.prometheusMetrics)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("X-Frame-Options", "DENY")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			if r.Method != "GET" && r.Method != "HEAD" {
				origin := r.Header.Get("Origin")
				if origin != "" {
					u, err := url.Parse(origin)
					if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host != r.Host {
						problem(w, 403, "cross-origin requests are not permitted")
						return
					}
				}
			}
		}
		mux.ServeHTTP(w, r)
	})
}
func respond(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func problem(w http.ResponseWriter, status int, message string) {
	respond(w, status, map[string]any{"error": message})
}
func decode(w http.ResponseWriter, r *http.Request, target any) bool {
	return decodeLimited(w, r, target, 64*1024)
}
func decodeLimited(w http.ResponseWriter, r *http.Request, target any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		problem(w, 400, "invalid JSON payload")
		return false
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		problem(w, 400, "only one JSON object is allowed")
		return false
	}
	return true
}
func newID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
func (a *API) create(w http.ResponseWriter, r *http.Request) {
	var v records.Record
	if !decode(w, r, &v) {
		return
	}
	if v.ID != "" {
		problem(w, 400, "ID is server-generated")
		return
	}
	id, err := newID()
	if err != nil {
		problem(w, 500, "unable to create record ID")
		return
	}
	v.ID = id
	if v.TTL == 0 {
		v.TTL = 300
	}
	v.Enabled = true
	a.save(w, v, 201)
}
func (a *API) update(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	found := false
	for _, v := range a.Records.List() {
		if v.ID == id {
			found = true
			break
		}
	}
	if !found {
		problem(w, 404, "record not found")
		return
	}
	var v records.Record
	if !decode(w, r, &v) {
		return
	}
	if v.ID != "" && v.ID != id {
		problem(w, 400, "ID mismatch")
		return
	}
	v.ID = id
	a.save(w, v, 200)
}
func (a *API) save(w http.ResponseWriter, v records.Record, status int) {
	now := time.Now().UTC().Truncate(time.Second)
	v.UpdatedAt = &now
	if err := a.Records.Save(v); err != nil {
		code := 400
		if errors.Is(err, records.ErrConflict) {
			code = 409
		}
		problem(w, code, err.Error())
		return
	}
	for _, stored := range a.Records.List() {
		if stored.ID == v.ID {
			v = stored
			break
		}
	}
	respond(w, status, v)
}

// maxBatchOperations bounds one bulk change; maxBatchBytes bounds its body.
const (
	maxBatchOperations = 5000
	maxBatchBytes      = 4 << 20
)

// batchRecord is a record as submitted in a batch. Enabled is optional there
// and defaults to true, so hand-written imports cannot create silently
// disabled records by omission.
type batchRecord struct {
	records.Record
	Enabled *bool `json:"enabled"`
}

func (b batchRecord) record(defaultEnabled bool) records.Record {
	r := b.Record
	r.Enabled = defaultEnabled
	if b.Enabled != nil {
		r.Enabled = *b.Enabled
	}
	return r
}

// batch applies creates, full-record updates and deletes as one atomic
// change. It backs imports and bulk edits: either everything is applied and
// published to the resolver together, or nothing is.
func (a *API) batch(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Create []batchRecord `json:"create"`
		Update []batchRecord `json:"update"`
		Delete []string      `json:"delete"`
	}
	if !decodeLimited(w, r, &req, maxBatchBytes) {
		return
	}
	total := len(req.Create) + len(req.Update) + len(req.Delete)
	if total == 0 {
		problem(w, 400, "batch contains no changes")
		return
	}
	if total > maxBatchOperations {
		problem(w, 400, fmt.Sprintf("batch exceeds %d changes", maxBatchOperations))
		return
	}
	existing := make(map[string]records.Record)
	for _, v := range a.Records.List() {
		existing[v.ID] = v
	}
	now := time.Now().UTC().Truncate(time.Second)
	upserts := make([]records.Record, 0, len(req.Create)+len(req.Update))
	for _, item := range req.Create {
		v := item.record(true)
		if v.ID != "" {
			problem(w, 400, "ID is server-generated")
			return
		}
		id, err := newID()
		if err != nil {
			problem(w, 500, "unable to create record ID")
			return
		}
		v.ID = id
		if v.TTL == 0 {
			v.TTL = 300
		}
		v.UpdatedAt = &now
		upserts = append(upserts, v)
	}
	for _, item := range req.Update {
		current, found := existing[item.ID]
		if !found {
			problem(w, 404, "record not found: "+item.ID)
			return
		}
		v := item.record(current.Enabled)
		v.UpdatedAt = &now
		upserts = append(upserts, v)
	}
	if err := a.Records.Apply(upserts, req.Delete); err != nil {
		switch {
		case errors.Is(err, records.ErrConflict):
			problem(w, 409, err.Error())
		case errors.Is(err, records.ErrNotFound):
			problem(w, 404, "record not found")
		default:
			problem(w, 400, err.Error())
		}
		return
	}
	respond(w, 200, map[string]any{"created": len(req.Create), "updated": len(req.Update), "deleted": len(req.Delete)})
}

// recordUsage reports how often each name was answered from local records.
func (a *API) recordUsage(w http.ResponseWriter, r *http.Request) {
	window := r.URL.Query().Get("window")
	if window == "" {
		window = "24h"
	}
	if !slices.Contains(observability.TrendWindows(), window) {
		problem(w, 400, "window must be one of "+strings.Join(observability.TrendWindows(), ", "))
		return
	}
	usage, err := a.Telemetry.WindowUsage(window)
	if err != nil {
		problem(w, 503, "query history unavailable")
		return
	}
	respond(w, 200, map[string]any{"window": window, "data": usage.Names, "covered_since": usage.CoveredSince})
}

// flushCache empties the upstream response cache on operator request.
func (a *API) flushCache(w http.ResponseWriter, r *http.Request) {
	respond(w, 200, map[string]any{"flushed": a.DNS.FlushCache()})
}

// system describes the running instance: build, uptime, listeners, the client
// access policy and query-log storage. It never includes secrets.
func (a *API) system(w http.ResponseWriter, r *http.Request) {
	respond(w, 200, map[string]any{
		"version":        buildinfo.Version,
		"go_version":     runtime.Version(),
		"started_at":     a.started.UTC(),
		"uptime_seconds": int64(time.Since(a.started).Seconds()),
		"runtime":        a.Runtime,
		"records":        len(a.Records.List()),
		"query_log":      a.queryLog(r.Context()),
	})
}
func (a *API) delete(w http.ResponseWriter, r *http.Request) {
	err := a.Records.Delete(r.PathValue("id"))
	if errors.Is(err, records.ErrNotFound) {
		problem(w, 404, "record not found")
		return
	}
	if err != nil {
		problem(w, 500, "record deletion failed")
		return
	}
	w.WriteHeader(204)
}
func (a *API) lookup(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Name string `json:"name"`
		Type string `json:"type"`
	}
	if !decode(w, r, &input) {
		return
	}
	name, err := records.Normalize(input.Name)
	if err != nil {
		problem(w, 400, err.Error())
		return
	}
	qtype, ok := dns.StringToType[strings.ToUpper(input.Type)]
	if !ok {
		problem(w, 400, "unsupported DNS type")
		return
	}
	started := time.Now()
	result, source, err := a.DNS.Resolve(r.Context(), name, qtype)
	if err != nil {
		problem(w, 502, "DNS lookup failed")
		return
	}
	answers := make([]string, 0, len(result.Answer))
	for _, rr := range result.Answer {
		answers = append(answers, rr.String())
	}
	respond(w, 200, map[string]any{"name": name, "type": strings.ToUpper(input.Type), "source": source, "rcode": dns.RcodeToString[result.Rcode], "answers": answers, "duration_ms": float64(time.Since(started).Microseconds()) / 1000})
}
func ListenAddress() string { return net.JoinHostPort("127.0.0.1", "8080") }

func (a *API) getUpstreams(w http.ResponseWriter, r *http.Request) {
	respond(w, 200, map[string]any{"data": a.DNS.UpstreamAddresses()})
}
func (a *API) putUpstreams(w http.ResponseWriter, r *http.Request) {
	if a.Settings == nil {
		problem(w, 503, "upstream configuration unavailable")
		return
	}
	var req struct {
		Addresses []string `json:"addresses"`
	}
	if !decode(w, r, &req) {
		return
	}
	normalized, err := settings.ValidateUpstreams(req.Addresses)
	if err != nil {
		problem(w, 400, err.Error())
		return
	}
	if err = a.Settings.SaveUpstreams(normalized); err != nil {
		problem(w, 500, "could not persist upstreams")
		return
	}
	if err = a.DNS.SetUpstreams(normalized); err != nil {
		problem(w, 500, "could not apply upstreams")
		return
	}
	respond(w, 200, map[string]any{"data": normalized})
}
