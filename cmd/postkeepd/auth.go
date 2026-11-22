package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"net/http"
	"path"
	"strings"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source"
)

// authChallenge is the WWW-Authenticate value sent with every 401.
const authChallenge = `Basic realm="postkeep", charset="UTF-8"`

var (
	// errAuthNotConfigured is returned when neither credentials nor an
	// explicit auth.disabled opt-out are configured.
	errAuthNotConfigured = errors.New("postkeepd: auth is not configured: set auth.username and auth.password " +
		"(POSTKEEP_AUTH_USERNAME / POSTKEEP_AUTH_PASSWORD), or set auth.disabled: true to run without authentication")
	errAuthBadUsername = errors.New("postkeepd: auth.username must not contain ':'")
)

// AuthConfig configures HTTP Basic auth for the /api/* and UI routes. The
// webhook ingest path (/in/{name}), /healthz, /readyz and /metrics are never
// covered: senders authenticate with a per-endpoint secret instead, and
// probes and scrapers must stay anonymous.
//
// Auth is on unless Disabled is set explicitly; postkeepd refuses to start
// with auth on and no credentials. It does not provide login pages,
// sessions, roles or TLS: run it behind a TLS terminator when exposed.
type AuthConfig struct {
	Disabled bool   `mapstructure:"disabled"`
	Username string `mapstructure:"username"`
	Password string `mapstructure:"password"`
}

func (a AuthConfig) validate() error {
	if a.Disabled {
		return nil
	}
	user := strings.TrimSpace(a.Username)
	pass := strings.TrimSpace(a.Password)
	if user == "" || pass == "" {
		return errAuthNotConfigured
	}
	if strings.Contains(user, ":") {
		return errAuthBadUsername
	}
	return nil
}

// middleware returns the handler wrapper to install, or nil when auth is
// explicitly disabled (logging a warning). The credentials are never logged.
func (a AuthConfig) middleware(log zerolog.Logger) (func(http.Handler) http.Handler, error) {
	if a.Disabled {
		log.Warn().Msg("http basic auth is DISABLED (auth.disabled): /api and UI routes are open to anyone who can reach the listener")
		return nil, nil
	}
	if err := a.validate(); err != nil {
		return nil, err
	}
	b := newBasicAuth(a.Username, a.Password)
	log.Info().Msg("http basic auth enabled for /api and UI routes")
	return b.wrap, nil
}

// basicAuth holds SHA-256 digests of the expected credentials. Comparing
// fixed-length digests with crypto/subtle keeps the comparison constant-time
// regardless of the length of what the client sent.
type basicAuth struct {
	user, pass [sha256.Size]byte
}

func newBasicAuth(username, password string) basicAuth {
	return basicAuth{user: sha256.Sum256([]byte(username)), pass: sha256.Sum256([]byte(password))}
}

// check reports whether the credentials match. Both fields are always
// compared, so a wrong username takes as long as a wrong password.
func (b basicAuth) check(username, password string) bool {
	uh := sha256.Sum256([]byte(username))
	ph := sha256.Sum256([]byte(password))
	userOK := subtle.ConstantTimeCompare(uh[:], b.user[:])
	passOK := subtle.ConstantTimeCompare(ph[:], b.pass[:])
	return userOK&passOK == 1
}

// isPublicPath reports whether a request path skips Basic auth. The path
// is cleaned first so a request like /in/../x is not treated as public.
// Everything else (including future UI routes) is protected by default.
func isPublicPath(p string) bool {
	p = cleanURLPath(p)
	return p == "/healthz" || p == "/readyz" || p == "/metrics" || p == "/in" || strings.HasPrefix(p, "/in/")
}

func cleanURLPath(p string) string {
	if p == "" {
		p = "/"
	}
	return path.Clean(p)
}

// wrap requires valid Basic credentials for every non-public path.
func (b basicAuth) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isPublicPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		user, pass, ok := r.BasicAuth()
		if !ok || !b.check(user, pass) {
			w.Header().Set("WWW-Authenticate", authChallenge)
			writeJSONError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		next.ServeHTTP(w, r)
	})
}

// handler is the HTTP surface served by Run: the shared mux, with CSRF
// checks on state-changing /api routes, wrapped in Basic auth unless it
// is explicitly disabled (s.auth == nil). Auth runs first, then CSRF.
// withNoSniff is the outermost wrapper so 401s, /api, ingest and the UI
// all receive X-Content-Type-Options: nosniff.
func (s *httpSource) handler(in source.Ingester) http.Handler {
	h := requireAPICSRF(s.mux(in))
	if s.auth != nil {
		h = s.auth(h)
	}
	return withNoSniff(h)
}
