package webassets

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func get(t *testing.T, target string, header ...string) *http.Response {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, req)
	return rec.Result()
}

// Every console page has its own URL, so opening one directly (a bookmark, a
// link pasted into chat, a reload) must return the app shell — never a
// redirect to the dashboard.
func TestPagePathsServeTheAppShell(t *testing.T) {
	for _, target := range []string{"/", "/records", "/queries?range=7d&rcode=!NOERROR", "/settings/upstreams", "/lookup?name=db.internal"} {
		res := get(t, target)
		if res.StatusCode != http.StatusOK {
			t.Fatalf("%s: expected 200, got %d (Location %q)", target, res.StatusCode, res.Header.Get("Location"))
		}
		if got := res.Header.Get("Content-Type"); !strings.HasPrefix(got, "text/html") {
			t.Fatalf("%s: expected HTML, got %q", target, got)
		}
		if got := res.Header.Get("Cache-Control"); got != "no-cache" {
			t.Fatalf("%s: the shell must revalidate, got Cache-Control %q", target, got)
		}
		body, _ := io.ReadAll(res.Body)
		if !strings.Contains(string(body), `id="app"`) {
			t.Fatalf("%s: response is not the app shell", target)
		}
	}
}

func TestMissingFilesStayNotFound(t *testing.T) {
	for _, target := range []string{"/assets/missing.js", "/favicon.ico", "/brand/nope.svg"} {
		if res := get(t, target); res.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: expected 404, got %d", target, res.StatusCode)
		}
	}
}

func TestShellIsCompressedAndRevalidates(t *testing.T) {
	res := get(t, "/records", "Accept-Encoding", "gzip, br")
	if res.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected a gzip response, got %q", res.Header.Get("Content-Encoding"))
	}
	reader, err := gzip.NewReader(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(reader)
	if !strings.Contains(string(body), `id="app"`) {
		t.Fatal("gzip body does not decode to the app shell")
	}
	etag := res.Header.Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag")
	}
	if again := get(t, "/records", "If-None-Match", etag); again.StatusCode != http.StatusNotModified {
		t.Fatalf("expected 304 on a matching ETag, got %d", again.StatusCode)
	}
}

func TestOnlyReadsAreAllowed(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/records", nil))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("expected 405, got %d", rec.Code)
	}
}
