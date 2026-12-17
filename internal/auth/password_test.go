package auth

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func passwordServer(t *testing.T) http.Handler {
	t.Helper()
	p, err := NewPassword("hunter2")
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	mux.HandleFunc("GET /api/v1/health", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	mux.HandleFunc("GET /api/v1/records", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(200) })
	p.Routes(mux)
	return p.Guard(mux)
}

func postPassword(h http.Handler, password, origin string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"password": password})
	req := httptest.NewRequest("POST", "/auth/login", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestPasswordRejectsEmpty(t *testing.T) {
	if _, err := NewPassword(""); err == nil {
		t.Fatal("empty password accepted")
	}
}

func TestPasswordGuardsUntilSignIn(t *testing.T) {
	h := passwordServer(t)
	for _, item := range []struct {
		path, location string
		want           int
	}{
		{"/", "/login", http.StatusSeeOther},
		{"/settings/access?x=1", "/login?next=%2Fsettings%2Faccess%3Fx%3D1", http.StatusSeeOther},
		{"/auth/login", "/login", http.StatusSeeOther},
		{"/api/v1/records", "", http.StatusUnauthorized},
		{"/metrics", "", http.StatusUnauthorized},
		{"/api/v1/session", "", http.StatusUnauthorized},
		{"/api/v1/health", "", http.StatusOK},
		{"/login", "", http.StatusOK},
		{"/assets/index-abc.js", "", http.StatusOK},
		{"/brand/quilldns-mark.svg", "", http.StatusOK},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", item.path, nil))
		if rec.Code != item.want || rec.Header().Get("Location") != item.location {
			t.Errorf("%s: got %d %q, want %d %q", item.path, rec.Code, rec.Header().Get("Location"), item.want, item.location)
		}
	}
}

func TestPasswordWrongIsRejected(t *testing.T) {
	rec := postPassword(passwordServer(t), "wrong", "")
	if rec.Code != http.StatusUnauthorized || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("got %d with cookies %v", rec.Code, rec.Result().Cookies())
	}
	if !strings.Contains(rec.Body.String(), `"error":"That password is not correct."`) {
		t.Errorf("failure is not explained as JSON: %s", rec.Body)
	}
}

func TestPasswordCrossOriginIsRejected(t *testing.T) {
	if rec := postPassword(passwordServer(t), "hunter2", "http://evil.example"); rec.Code != http.StatusForbidden {
		t.Fatalf("got %d", rec.Code)
	}
}

func TestPasswordSignInAndOut(t *testing.T) {
	h := passwordServer(t)
	rec := postPassword(h, "hunter2", "http://example.com")
	if rec.Code != http.StatusNoContent {
		t.Fatalf("sign-in: got %d", rec.Code)
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].Secure {
		t.Fatalf("unexpected cookies %+v", cookies)
	}
	get := func(path string) int {
		req := httptest.NewRequest("GET", path, nil)
		req.AddCookie(cookies[0])
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	if code := get("/api/v1/records"); code != http.StatusOK {
		t.Fatalf("signed-in API call: got %d", code)
	}
	if code := get("/api/v1/session"); code != http.StatusOK {
		t.Fatalf("signed-in session: got %d", code)
	}
	if code := get("/login"); code != http.StatusSeeOther {
		t.Fatalf("signed-in visit to /login: got %d, want redirect to the console", code)
	}
	req := httptest.NewRequest("POST", "/auth/logout", nil)
	req.AddCookie(cookies[0])
	out := httptest.NewRecorder()
	h.ServeHTTP(out, req)
	if out.Code != http.StatusNoContent {
		t.Fatalf("sign-out: got %d", out.Code)
	}
	if code := get("/api/v1/records"); code != http.StatusUnauthorized {
		t.Fatalf("after sign-out: got %d", code)
	}
}

func TestPasswordCookieSecureBehindHTTPSProxy(t *testing.T) {
	req := httptest.NewRequest("POST", "/auth/login", strings.NewReader(`{"password":"hunter2"}`))
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	passwordServer(t).ServeHTTP(rec, req)
	if c := rec.Result().Cookies(); len(c) != 1 || !c[0].Secure {
		t.Fatalf("cookie not Secure behind HTTPS proxy: %+v", c)
	}
}

func TestPasswordRejectsMalformedRequest(t *testing.T) {
	req := httptest.NewRequest("POST", "/auth/login", strings.NewReader("password=hunter2"))
	rec := httptest.NewRecorder()
	passwordServer(t).ServeHTTP(rec, req)
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("got %d", rec.Code)
	}
}
