package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func call(t *testing.T, h http.Handler, method, path, body string) (int, map[string]any) {
	t.Helper()
	r := httptest.NewRecorder()
	h.ServeHTTP(r, httptest.NewRequest(method, path, bytes.NewBufferString(body)))
	var decoded map[string]any
	if r.Body.Len() > 0 {
		if err := json.Unmarshal(r.Body.Bytes(), &decoded); err != nil {
			t.Fatalf("%s %s: invalid JSON %q", method, path, r.Body.String())
		}
	}
	return r.Code, decoded
}

func listRecords(t *testing.T, h http.Handler) map[string]map[string]any {
	t.Helper()
	_, body := call(t, h, "GET", "/api/v1/records", "")
	byName := make(map[string]map[string]any)
	for _, item := range body["data"].([]any) {
		record := item.(map[string]any)
		byName[record["name"].(string)+" "+record["type"].(string)] = record
	}
	return byName
}

func TestBatchAppliesCreatesUpdatesAndDeletesTogether(t *testing.T) {
	h := fixture(t)
	code, _ := call(t, h, "POST", "/api/v1/records/batch", `{"create":[
		{"name":"a.corp.test","type":"A","value":"10.0.0.1","ttl":60,"note":"owned by platform"},
		{"name":"b.corp.test","type":"A","value":"10.0.0.1"},
		{"name":"c.corp.test","type":"A","value":"10.0.0.1","enabled":false}]}`)
	if code != 200 {
		t.Fatalf("batch create: %d", code)
	}
	stored := listRecords(t, h)
	a, b, c := stored["a.corp.test. A"], stored["b.corp.test. A"], stored["c.corp.test. A"]
	if a == nil || b == nil || c == nil {
		t.Fatalf("records missing after batch: %v", stored)
	}
	if a["note"] != "owned by platform" || a["updated_at"] == nil || a["enabled"] != true {
		t.Fatalf("created record lost fields: %v", a)
	}
	if b["ttl"].(float64) != 300 || b["enabled"] != true || c["enabled"] != false {
		t.Fatalf("defaults not applied: b=%v c=%v", b, c)
	}

	// Retarget a, disable b by omission-safe update, delete c — one change.
	body, _ := json.Marshal(map[string]any{
		"update": []map[string]any{
			{"id": a["id"], "name": "a.corp.test", "type": "A", "value": "10.0.0.9", "ttl": 60},
			{"id": b["id"], "name": "b.corp.test", "type": "A", "value": "10.0.0.1", "ttl": 300, "enabled": false},
		},
		"delete": []any{c["id"]},
	})
	code, result := call(t, h, "POST", "/api/v1/records/batch", string(body))
	if code != 200 || result["updated"].(float64) != 2 || result["deleted"].(float64) != 1 {
		t.Fatalf("batch edit: %d %v", code, result)
	}
	stored = listRecords(t, h)
	if len(stored) != 2 || stored["a.corp.test. A"]["value"] != "10.0.0.9" || stored["a.corp.test. A"]["enabled"] != true || stored["b.corp.test. A"]["enabled"] != false {
		t.Fatalf("unexpected state after batch edit: %v", stored)
	}
}

func TestBatchIsAllOrNothing(t *testing.T) {
	h := fixture(t)
	if code, _ := call(t, h, "POST", "/api/v1/records/batch", `{"create":[{"name":"keep.corp.test","type":"A","value":"10.0.0.1"}]}`); code != 200 {
		t.Fatalf("seed: %d", code)
	}
	for name, tc := range map[string]struct {
		body string
		code int
	}{
		"invalid entry":    {`{"create":[{"name":"ok.corp.test","type":"A","value":"10.0.0.2"},{"name":"bad.corp.test","type":"A","value":"not-an-ip"}]}`, 400},
		"duplicate":        {`{"create":[{"name":"ok.corp.test","type":"A","value":"10.0.0.2"},{"name":"keep.corp.test","type":"A","value":"10.0.0.1"}]}`, 409},
		"cname conflict":   {`{"create":[{"name":"ok.corp.test","type":"A","value":"10.0.0.2"},{"name":"keep.corp.test","type":"CNAME","value":"x.corp.test"}]}`, 409},
		"unknown delete":   {`{"create":[{"name":"ok.corp.test","type":"A","value":"10.0.0.2"}],"delete":["missing"]}`, 404},
		"unknown update":   {`{"update":[{"id":"missing","name":"ok.corp.test","type":"A","value":"10.0.0.2"}]}`, 404},
		"client-chosen id": {`{"create":[{"id":"mine","name":"ok.corp.test","type":"A","value":"10.0.0.2"}]}`, 400},
		"empty":            {`{}`, 400},
	} {
		code, body := call(t, h, "POST", "/api/v1/records/batch", tc.body)
		if code != tc.code || body["error"] == nil {
			t.Fatalf("%s: got %d %v, want %d", name, code, body, tc.code)
		}
		if stored := listRecords(t, h); len(stored) != 1 || stored["keep.corp.test. A"] == nil {
			t.Fatalf("%s: rejected batch still changed records: %v", name, stored)
		}
	}
	_, body := call(t, h, "POST", "/api/v1/records/batch", `{"create":[{"name":"ok.corp.test","type":"A","value":"10.0.0.2"},{"name":"bad.corp.test","type":"A","value":"not-an-ip"}]}`)
	if message, _ := body["error"].(string); !bytes.Contains([]byte(message), []byte("bad.corp.test")) {
		t.Fatalf("batch error does not name the failing record: %q", message)
	}
}

func TestOperationalEndpoints(t *testing.T) {
	h := sqliteFixture(t, 30)
	code, overview := getJSON(t, h, "/api/v1/metrics/overview?window=24h")
	if code != 200 {
		t.Fatalf("overview: %d", code)
	}
	current := overview["current"].(map[string]any)
	// The fixture's one live event is flushed asynchronously; the 30 persisted
	// ones must already be charted.
	if current["queries"].(float64) < 30 || len(overview["series"].([]any)) != 96 || overview["previous"] == nil {
		t.Fatalf("unexpected overview: queries=%v series=%d", current["queries"], len(overview["series"].([]any)))
	}
	if code, _ := getJSON(t, h, "/api/v1/metrics/overview?window=2y"); code != 400 {
		t.Fatalf("unknown overview window: %d", code)
	}

	code, usage := getJSON(t, h, "/api/v1/records/usage?window=24h")
	if code != 200 || usage["data"].(map[string]any)["host0.example.test."] == nil {
		t.Fatalf("usage: %d %v", code, usage)
	}

	code, system := getJSON(t, h, "/api/v1/system")
	if code != 200 || system["version"] == nil || system["runtime"] == nil {
		t.Fatalf("system: %d %v", code, system)
	}
	if log := system["query_log"].(map[string]any); log["rows"].(float64) != 30 || log["persistent"] != true {
		t.Fatalf("unexpected query log stats: %v", log)
	}

	code, tops := getJSON(t, h, "/api/v1/metrics/tops?window=24h")
	data := tops["data"].(map[string]any)
	if code != 200 || len(data["problems"].([]any)) == 0 || data["unique_clients"].(float64) != 3 {
		t.Fatalf("tops: %d %v", code, data)
	}

	code, failed := getJSON(t, h, "/api/v1/queries?rcode=!NOERROR&count=1")
	if code != 200 || failed["total"].(float64) != 3 {
		t.Fatalf("negated rcode filter: %d %v", code, failed["total"])
	}

	if code, _ := call(t, h, "POST", "/api/v1/records", `{"name":"local.test","type":"A","value":"10.0.0.2","ttl":60}`); code != 201 {
		t.Fatalf("create: %d", code)
	}
	code, lookup := call(t, h, "POST", "/api/v1/dns/resolve", `{"name":"local.test","type":"a"}`)
	if code != 200 || lookup["source"] != "local" || lookup["type"] != "A" || lookup["name"] != "local.test." {
		t.Fatalf("lookup must report its source: %d %v", code, lookup)
	}
	code, flushed := call(t, h, "POST", "/api/v1/cache/flush", "")
	if code != 200 || flushed["flushed"] == nil {
		t.Fatalf("cache flush: %d %v", code, flushed)
	}
}
