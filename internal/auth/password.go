package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// passwordSession is how long a password sign-in lasts. Sessions live in
// memory only, so a restart signs everyone out regardless.
const passwordSession = 7 * 24 * time.Hour

// failureDelay slows every wrong password down so guessing stays impractical
// without any per-client bookkeeping.
const failureDelay = time.Second

// Password protects the management plane with a single shared password, for
// self-hosters who want sign-in without running an identity provider.
type Password struct {
	digest   [32]byte
	mu       sync.Mutex
	sessions map[[32]byte]time.Time
	// attempts serializes password checks so the failure delay also bounds
	// how fast concurrent guesses can be made.
	attempts sync.Mutex
}

// NewPassword returns a password authenticator. Surrounding whitespace in the
// password is kept: it is compared exactly as configured.
func NewPassword(password string) (*Password, error) {
	if password == "" {
		return nil, errors.New("password must not be empty")
	}
	return &Password{digest: sha256.Sum256([]byte(password)), sessions: make(map[[32]byte]time.Time)}, nil
}

func (p *Password) Routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /auth/login", p.form)
	mux.HandleFunc("POST /auth/login", p.login)
	mux.HandleFunc("POST /auth/logout", p.logout)
	mux.HandleFunc("GET /api/v1/session", p.whoami)
}

// secure reports whether the browser reached us over HTTPS, directly or
// through a reverse proxy, so the cookie is only marked Secure when it can
// actually be sent back.
func secure(r *http.Request) bool {
	return r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
}

// sameOrigin rejects cross-site form posts. Browsers that send no Origin
// header (old ones, or non-browser clients) are allowed, as elsewhere.
func sameOrigin(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Host == r.Host
}

func (p *Password) setCookie(w http.ResponseWriter, r *http.Request, value string, age int) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: value, Path: "/", HttpOnly: true, Secure: secure(r), SameSite: http.SameSiteLaxMode, MaxAge: age})
}

func (p *Password) form(w http.ResponseWriter, r *http.Request) {
	if p.valid(r) {
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	renderLogin(w, http.StatusOK, false)
}

func (p *Password) login(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "invalid origin", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form", http.StatusBadRequest)
		return
	}
	given := sha256.Sum256([]byte(r.PostForm.Get("password")))
	p.attempts.Lock()
	ok := subtle.ConstantTimeCompare(given[:], p.digest[:]) == 1
	if !ok {
		time.Sleep(failureDelay)
	}
	p.attempts.Unlock()
	if !ok {
		renderLogin(w, http.StatusUnauthorized, true)
		return
	}
	secret, err := random()
	if err != nil {
		http.Error(w, "login unavailable", http.StatusServiceUnavailable)
		return
	}
	now := time.Now()
	p.mu.Lock()
	for k, expires := range p.sessions {
		if now.After(expires) {
			delete(p.sessions, k)
		}
	}
	p.sessions[sha256.Sum256([]byte(secret))] = now.Add(passwordSession)
	p.mu.Unlock()
	p.setCookie(w, r, secret, int(passwordSession.Seconds()))
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (p *Password) valid(r *http.Request) bool {
	cookie, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	hash := sha256.Sum256([]byte(cookie.Value))
	p.mu.Lock()
	defer p.mu.Unlock()
	expires, ok := p.sessions[hash]
	if ok && time.Now().After(expires) {
		delete(p.sessions, hash)
		return false
	}
	return ok
}

func (p *Password) whoami(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	ok := p.valid(r)
	if !ok {
		w.WriteHeader(http.StatusUnauthorized)
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"mode": "password", "authenticated": ok})
}

func (p *Password) logout(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "invalid origin", http.StatusForbidden)
		return
	}
	if cookie, err := r.Cookie(sessionCookie); err == nil {
		p.mu.Lock()
		delete(p.sessions, sha256.Sum256([]byte(cookie.Value)))
		p.mu.Unlock()
	}
	p.setCookie(w, r, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func (p *Password) Guard(next http.Handler) http.Handler {
	return guard(p.valid, next)
}

// guard lets the health probe, the sign-in routes and the login page's own
// brand mark through, and requires a session for everything else: API calls
// get 401, page loads are sent to the login page.
func guard(valid func(*http.Request) bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" || r.URL.Path == "/brand/quilldns-mark.svg" || strings.HasPrefix(r.URL.Path, "/auth/") || valid(r) {
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/metrics" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		http.Redirect(w, r, "/auth/login", http.StatusSeeOther)
	})
}

func renderLogin(w http.ResponseWriter, status int, failed bool) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; img-src 'self'; form-action 'self'; frame-ancestors 'none'")
	w.WriteHeader(status)
	_ = loginPage.Execute(w, map[string]any{"Failed": failed})
}

var loginPage = template.Must(template.New("login").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light dark">
<title>Sign in · QuillDNS</title>
<style>
  :root { --bg: #f6f7f9; --card: #fff; --fg: #14161a; --muted: #5b6270; --line: #dfe2e7; --accent: #2f6fed; --bad: #c43d3d; }
  @media (prefers-color-scheme: dark) { :root { --bg: #0f1115; --card: #171a20; --fg: #e8eaee; --muted: #9aa1ad; --line: #2a2f38; --accent: #5b8ef5; --bad: #f07272; } }
  * { box-sizing: border-box; }
  body { margin: 0; min-height: 100vh; display: grid; place-items: center; background: var(--bg); color: var(--fg); font: 15px/1.5 system-ui, -apple-system, "Segoe UI", sans-serif; }
  main { width: min(360px, calc(100vw - 32px)); background: var(--card); border: 1px solid var(--line); border-radius: 12px; padding: 28px; }
  header { display: flex; align-items: center; gap: 10px; margin-bottom: 20px; }
  header img { width: 28px; height: 28px; }
  h1 { font-size: 18px; margin: 0; }
  label { display: block; font-size: 13px; color: var(--muted); margin-bottom: 6px; }
  input { width: 100%; padding: 9px 11px; border: 1px solid var(--line); border-radius: 8px; background: transparent; color: inherit; font: inherit; }
  input:focus { outline: 2px solid var(--accent); outline-offset: 1px; border-color: transparent; }
  button { width: 100%; margin-top: 16px; padding: 9px; border: 0; border-radius: 8px; background: var(--accent); color: #fff; font: inherit; font-weight: 600; cursor: pointer; }
  .error { color: var(--bad); font-size: 13px; margin: 10px 0 0; }
</style>
</head>
<body>
<main>
  <header><img src="/brand/quilldns-mark.svg" alt=""><h1>QuillDNS</h1></header>
  <form method="post" action="/auth/login">
    <label for="password">Password</label>
    <input id="password" name="password" type="password" autocomplete="current-password" required autofocus>
    {{if .Failed}}<p class="error" role="alert">That password is not correct.</p>{{end}}
    <button type="submit">Sign in</button>
  </form>
</main>
</body>
</html>
`))
