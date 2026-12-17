package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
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
	// The sign-in form is the console's own /login page; this keeps the
	// older address working.
	mux.HandleFunc("GET /auth/login", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/login", http.StatusSeeOther)
	})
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

func (p *Password) login(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		problem(w, http.StatusForbidden, "cross-origin requests are not permitted")
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		problem(w, http.StatusBadRequest, "invalid sign-in request")
		return
	}
	given := sha256.Sum256([]byte(body.Password))
	p.attempts.Lock()
	ok := subtle.ConstantTimeCompare(given[:], p.digest[:]) == 1
	if !ok {
		time.Sleep(failureDelay)
	}
	p.attempts.Unlock()
	if !ok {
		problem(w, http.StatusUnauthorized, "That password is not correct.")
		return
	}
	secret, err := random()
	if err != nil {
		problem(w, http.StatusServiceUnavailable, "sign-in is unavailable")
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
	w.WriteHeader(http.StatusNoContent)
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
		problem(w, http.StatusForbidden, "cross-origin requests are not permitted")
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
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		signedIn := p.valid(r)
		// A signed-in visit to the sign-in page goes straight to the console.
		if r.URL.Path == "/login" && signedIn {
			http.Redirect(w, r, "/", http.StatusSeeOther)
			return
		}
		// The sign-in page is part of the console, so it needs the console's
		// shell and bundled assets. They are static code with no data in them.
		if r.URL.Path == "/login" || strings.HasPrefix(r.URL.Path, "/assets/") || strings.HasPrefix(r.URL.Path, "/brand/") {
			next.ServeHTTP(w, r)
			return
		}
		guard(func(*http.Request) bool { return signedIn }, "/login", next).ServeHTTP(w, r)
	})
}

// guard lets the health probe and the sign-in routes through and requires a
// session for everything else: API calls get a JSON 401 the console reacts
// to, page loads are sent to login with the page to return to.
func guard(valid func(*http.Request) bool, login string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/health" || strings.HasPrefix(r.URL.Path, "/auth/") || valid(r) {
			next.ServeHTTP(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/") || r.URL.Path == "/metrics" {
			problem(w, http.StatusUnauthorized, "sign-in required")
			return
		}
		target := login
		if login == "/login" && r.URL.Path != "/" {
			target += "?" + url.Values{"next": {r.URL.RequestURI()}}.Encode()
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	})
}

func problem(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
