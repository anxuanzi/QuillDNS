package auth

import (
	"net/http"
	"net/http/httptest"
	"net/url"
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
	req := httptest.NewRequest("POST", "/auth/login", strings.NewReader(url.Values{"password": {password}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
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
	for path, want := range map[string]int{
		"/":               http.StatusSeeOther,
		"/api/v1/records": http.StatusUnauthorized,
		"/api/v1/session": http.StatusUnauthorized,
		"/api/v1/health":  http.StatusOK,
		"/auth/login":     http.StatusOK,
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		if rec.Code != want {
			t.Errorf("%s: got %d want %d", path, rec.Code, want)
		}
	}
}

func TestPasswordWrongIsRejected(t *testing.T) {
	rec := postPassword(passwordServer(t), "wrong", "")
	if rec.Code != http.StatusUnauthorized || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("got %d with cookies %v", rec.Code, rec.Result().Cookies())
	}
	if !strings.Contains(rec.Body.String(), "not correct") {
		t.Error("login page does not explain the failure")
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
	if rec.Code != http.StatusSeeOther {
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
	req := httptest.NewRequest("POST", "/auth/login", strings.NewReader("password=hunter2"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-Forwarded-Proto", "https")
	rec := httptest.NewRecorder()
	passwordServer(t).ServeHTTP(rec, req)
	if c := rec.Result().Cookies(); len(c) != 1 || !c[0].Secure {
		t.Fatalf("cookie not Secure behind HTTPS proxy: %+v", c)
	}
}
