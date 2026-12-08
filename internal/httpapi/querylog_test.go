package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/anxuanzi/QuillDNS/internal/dnsserver"
	"github.com/anxuanzi/QuillDNS/internal/observability"
	"github.com/anxuanzi/QuillDNS/internal/records"
	"github.com/anxuanzi/QuillDNS/internal/settings"
)

// queryLogFixture serves the API over a persisted log holding old and recent queries.
func queryLogFixture(t *testing.T) (http.Handler, *settings.Store) {
	t.Helper()
	dir := t.TempDir()
	store, err := records.Open(filepath.Join(dir, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	saved, err := settings.Open(filepath.Join(dir, "db.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = saved.Close() })
	path := filepath.Join(dir, "queries.sqlite")
	collector, err := observability.Open(path, 64, 7, 100_000)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	for i := range 12 {
		age := 30 * time.Minute
		if i < 8 {
			age = 72 * time.Hour
		}
		collector.Record(observability.Event{Time: now.Add(-age), Name: "host.example.test.", Type: "A", Client: "10.0.0.1:5353", Source: "local", Rcode: "NOERROR", DurationMS: 1})
	}
	if err := collector.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if collector, err = observability.Open(path, 64, 7, 100_000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = collector.Close(context.Background()) })
	api := &API{Records: store, Settings: saved, DNS: dnsserver.New(store, collector, []string{"127.0.0.1:53"}), Telemetry: collector,
		Runtime: Runtime{LogRetention: settings.LogRetention{Days: 7, MaxRows: 100_000}}}
	return api.Handler(), saved
}

func send(t *testing.T, handler http.Handler, method, path, payload string) (int, map[string]any) {
	t.Helper()
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, httptest.NewRequest(method, path, bytes.NewBufferString(payload)))
	var body map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatalf("%s %s: invalid JSON response %q", method, path, recorder.Body.String())
	}
	return recorder.Code, body
}

func TestRetentionCanBeChangedAndResetFromTheConsole(t *testing.T) {
	handler, saved := queryLogFixture(t)
	_, system := getJSON(t, handler, "/api/v1/system")
	log := system["query_log"].(map[string]any)
	if log["retention_source"] != "startup" || log["retention_days"] != float64(7) || log["max_rows"] != float64(100_000) {
		t.Fatalf("unexpected startup retention: %v", log)
	}
	if limits := log["limits"].(map[string]any); limits["max_days"] != float64(365) || limits["min_rows"] != float64(1000) {
		t.Fatalf("limits not reported: %v", limits)
	}

	for _, invalid := range []string{`{"retention_days":0,"max_rows":100000}`, `{"retention_days":7,"max_rows":10}`, `{"retention_days":7}`, `{"days":7,"max_rows":100000}`} {
		if code, _ := send(t, handler, "PUT", "/api/v1/queries/retention", invalid); code != 400 {
			t.Errorf("%s accepted with %d", invalid, code)
		}
	}
	code, body := send(t, handler, "PUT", "/api/v1/queries/retention", `{"retention_days":30,"max_rows":2000000}`)
	if code != 200 || body["retention_source"] != "console" || body["retention_days"] != float64(30) || body["max_rows"] != float64(2_000_000) {
		t.Fatalf("save retention: %d %v", code, body)
	}
	if persisted, found, _ := saved.LogRetention(); !found || persisted.Days != 30 {
		t.Fatalf("retention not persisted: %+v %v", persisted, found)
	}
	if startup := body["startup"].(map[string]any); startup["retention_days"] != float64(7) {
		t.Fatalf("startup retention lost: %v", startup)
	}

	code, body = send(t, handler, "DELETE", "/api/v1/queries/retention", "")
	if code != 200 || body["retention_source"] != "startup" || body["retention_days"] != float64(7) || body["max_rows"] != float64(100_000) {
		t.Fatalf("reset retention: %d %v", code, body)
	}
}

func TestPurgeRequiresOneExplicitScope(t *testing.T) {
	handler, _ := queryLogFixture(t)
	for _, invalid := range []string{`{}`, `{"statistics":true}`, `{"all":true,"older_than_days":3}`, `{"older_than_days":0}`, `{"older_than_days":400}`, `{"before":"2999-01-01T00:00:00Z"}`} {
		if code, _ := send(t, handler, "POST", "/api/v1/queries/purge", invalid); code != 400 {
			t.Errorf("%s accepted with %d", invalid, code)
		}
	}
	if _, body := getJSON(t, handler, "/api/v1/queries?count=1"); body["total"] != float64(12) {
		t.Fatalf("a rejected purge removed rows: %v", body["total"])
	}
}

func TestPurgeRemovesOldQueriesThenEverything(t *testing.T) {
	handler, _ := queryLogFixture(t)
	code, body := send(t, handler, "POST", "/api/v1/queries/purge", `{"older_than_days":1}`)
	if code != 200 || body["deleted"] != float64(8) || body["statistics_cleared"] != false {
		t.Fatalf("purge older: %d %v", code, body)
	}
	if _, page := getJSON(t, handler, "/api/v1/queries?count=1"); page["total"] != float64(4) {
		t.Fatalf("%v rows left, want 4", page["total"])
	}
	// Statistics outlive the rows unless asked otherwise.
	if _, overview := getJSON(t, handler, "/api/v1/metrics/overview?window=7d"); overview["current"].(map[string]any)["queries"] != float64(12) {
		t.Fatalf("statistics were touched: %v", overview["current"])
	}

	code, body = send(t, handler, "POST", "/api/v1/queries/purge", `{"all":true,"statistics":true}`)
	if code != 200 || body["deleted"] != float64(4) || body["statistics_cleared"] != true {
		t.Fatalf("purge all: %d %v", code, body)
	}
	if log := body["query_log"].(map[string]any); log["rows"] != float64(0) {
		t.Fatalf("log not empty: %v", log)
	}
	if _, overview := getJSON(t, handler, "/api/v1/metrics/overview?window=7d"); overview["current"].(map[string]any)["queries"] != float64(0) {
		t.Fatalf("statistics survived: %v", overview["current"])
	}
}
