package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source/webhook"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

type nopIngester struct{}

func (nopIngester) Ingest(context.Context, store.NewEvent) (store.Event, []store.Job, error) {
	return store.Event{}, nil, nil
}

func uiTestHandler(t *testing.T, auth *AuthConfig) http.Handler {
	t.Helper()
	wh, err := webhook.New(webhook.Config{Endpoints: []webhook.Endpoint{{Name: "open"}}})
	if err != nil {
		t.Fatal(err)
	}
	s := newHTTPSource(wh, nil, stubTimeline{err: store.ErrNotFound})
	s.store = openTestDB(t)
	if db, ok := s.store.(*sqlite.DB); ok {
		s.ready = db.Ready
	}
	s.log = zerolog.Nop()
	s.now = func() time.Time { return time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC) }
	if auth != nil {
		wrap, err := auth.middleware(zerolog.Nop())
		if err != nil {
			t.Fatal(err)
		}
		s.auth = wrap
	}
	return s.handler(nopIngester{})
}

func doUI(h http.Handler, method, path string, hdr http.Header, user, pass string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	for k, vs := range hdr {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if user != "" || pass != "" {
		req.SetBasicAuth(user, pass)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func decodeMaybeGzip(t *testing.T, rr *httptest.ResponseRecorder) string {
	t.Helper()
	if rr.Header().Get("Content-Encoding") != "gzip" {
		return rr.Body.String()
	}
	gr, err := gzip.NewReader(bytes.NewReader(rr.Body.Bytes()))
	if err != nil {
		t.Fatalf("gzip: %v", err)
	}
	defer gr.Close()
	b, err := io.ReadAll(gr)
	if err != nil {
		t.Fatalf("gunzip: %v", err)
	}
	return string(b)
}

func TestUIRequiresAuth(t *testing.T) {
	auth := &AuthConfig{Username: "admin", Password: "s3cret"}
	h := uiTestHandler(t, auth)

	for _, p := range []string{"/", "/settings", "/assets/missing.js"} {
		rr := doUI(h, http.MethodGet, p, nil, "", "")
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("%s without creds = %d, want 401", p, rr.Code)
		}
		if ch := rr.Header().Get("WWW-Authenticate"); !strings.HasPrefix(ch, "Basic realm=") {
			t.Fatalf("%s WWW-Authenticate = %q", p, ch)
		}
	}

	rr := doUI(h, http.MethodGet, "/", nil, "admin", "s3cret")
	if rr.Code != http.StatusOK {
		t.Fatalf("GET / with creds = %d", rr.Code)
	}
	if !strings.Contains(decodeMaybeGzip(t, rr), "Postkeep") {
		t.Fatal("authenticated / did not serve the UI")
	}

	// Public paths stay open and are not swallowed by the SPA.
	if rr := doUI(h, http.MethodGet, "/healthz", nil, "", ""); rr.Code != http.StatusOK || rr.Body.String() != "ok\n" {
		t.Fatalf("healthz = %d %q", rr.Code, rr.Body.String())
	}
	if rr := doUI(h, http.MethodGet, "/readyz", nil, "", ""); rr.Code != http.StatusOK || rr.Body.String() != "ok\n" {
		t.Fatalf("readyz = %d %q", rr.Code, rr.Body.String())
	}
	rr = doUI(h, http.MethodPost, "/in/open", nil, "", "")
	if rr.Code == http.StatusUnauthorized {
		t.Fatal("ingest required auth")
	}
	if strings.Contains(rr.Header().Get("Content-Type"), "text/html") || strings.Contains(rr.Body.String(), `id="root"`) {
		t.Fatalf("ingest served the UI: %d %s", rr.Code, rr.Body.Bytes())
	}
}

func TestUIFallbackAndAPINotSwallowed(t *testing.T) {
	h := uiTestHandler(t, nil)

	rr := doUI(h, http.MethodGet, "/", nil, "", "")
	if rr.Code != http.StatusOK || !strings.Contains(decodeMaybeGzip(t, rr), `id="root"`) {
		t.Fatalf("GET / = %d %s", rr.Code, rr.Body.Bytes())
	}
	if rr.Header().Get("Cache-Control") != "private, no-cache" {
		t.Fatalf("index Cache-Control = %q", rr.Header().Get("Cache-Control"))
	}

	rr = doUI(h, http.MethodGet, "/settings", nil, "", "")
	if rr.Code != http.StatusOK || rr.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("GET /settings = %d %q", rr.Code, rr.Header().Get("Content-Type"))
	}
	if !strings.Contains(decodeMaybeGzip(t, rr), "Postkeep") {
		t.Fatal("/settings did not fall back to index.html")
	}

	// Known API route still serves JSON, not the SPA.
	rr = doUI(h, http.MethodGet, "/api/counts", nil, "", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /api/counts = %d %s", rr.Code, rr.Body.Bytes())
	}
	ct := rr.Header().Get("Content-Type")
	if !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("/api/counts Content-Type = %q", ct)
	}
	if strings.Contains(rr.Body.String(), "<!doctype html>") || strings.Contains(rr.Body.String(), `id="root"`) {
		t.Fatal("/api/counts was swallowed by the SPA fallback")
	}

	// Unknown /api path must 404, not return index.html.
	rr = doUI(h, http.MethodGet, "/api/does-not-exist", nil, "", "")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("GET /api/does-not-exist = %d, want 404", rr.Code)
	}
	if strings.Contains(decodeMaybeGzip(t, rr), `id="root"`) || rr.Header().Get("Content-Type") == "text/html; charset=utf-8" {
		t.Fatal("unknown /api path served the UI")
	}

	// Timeline still works.
	rr = doUI(h, http.MethodGet, "/api/events/1/timeline", nil, "", "")
	if rr.Code != http.StatusNotFound {
		t.Fatalf("timeline = %d, want 404 for missing event", rr.Code)
	}
	if !strings.HasPrefix(rr.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("timeline Content-Type = %q", rr.Header().Get("Content-Type"))
	}
}

func TestUIGzipAndHashedCacheHeaders(t *testing.T) {
	h := uiTestHandler(t, nil)

	rr := doUI(h, http.MethodGet, "/", http.Header{"Accept-Encoding": []string{"gzip"}}, "", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("GET / gzip = %d", rr.Code)
	}
	if rr.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("index Content-Encoding = %q", rr.Header().Get("Content-Encoding"))
	}
	if rr.Header().Get("Vary") != "Accept-Encoding" {
		t.Fatalf("index Vary = %q", rr.Header().Get("Vary"))
	}
	html := decodeMaybeGzip(t, rr)
	if !strings.Contains(html, "Postkeep") {
		t.Fatalf("gunzipped index unexpected: %s", html)
	}

	asset := hashedAssetFromIndex(t, html)
	rr = doUI(h, http.MethodGet, asset, http.Header{"Accept-Encoding": []string{"gzip"}}, "", "")
	if rr.Code != http.StatusOK {
		t.Fatalf("GET %s = %d", asset, rr.Code)
	}
	if cc := rr.Header().Get("Cache-Control"); cc != "private, max-age=31536000, immutable" {
		t.Fatalf("%s Cache-Control = %q", asset, cc)
	}
	if !strings.Contains(asset, ".css") && rr.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("%s Content-Encoding = %q", asset, rr.Header().Get("Content-Encoding"))
	}
	ct := rr.Header().Get("Content-Type")
	switch {
	case strings.HasSuffix(asset, ".js") && ct != "text/javascript; charset=utf-8":
		t.Fatalf("%s Content-Type = %q", asset, ct)
	case strings.HasSuffix(asset, ".css") && ct != "text/css; charset=utf-8":
		t.Fatalf("%s Content-Type = %q", asset, ct)
	}
}

func hashedAssetFromIndex(t *testing.T, html string) string {
	t.Helper()
	for _, prefix := range []string{`src="`, `href="`} {
		rest := html
		for {
			i := strings.Index(rest, prefix)
			if i < 0 {
				break
			}
			rest = rest[i+len(prefix):]
			j := strings.Index(rest, `"`)
			if j < 0 {
				break
			}
			p := rest[:j]
			rest = rest[j+1:]
			if strings.HasPrefix(p, "/assets/") && (strings.HasSuffix(p, ".js") || strings.HasSuffix(p, ".css")) {
				return p
			}
		}
	}
	t.Fatal("no hashed /assets/* reference in index.html")
	return ""
}

func TestUITrailingSlashAndSecurityHeaders(t *testing.T) {
	h := uiTestHandler(t, nil)

	rr := doUI(h, http.MethodGet, "/settings/", nil, "", "")
	if rr.Code != http.StatusOK || rr.Header().Get("Content-Type") != "text/html; charset=utf-8" {
		t.Fatalf("GET /settings/ = %d %q", rr.Code, rr.Header().Get("Content-Type"))
	}
	if !strings.Contains(decodeMaybeGzip(t, rr), "Postkeep") {
		t.Fatal("/settings/ did not serve the app")
	}

	rr = doUI(h, http.MethodGet, "/", nil, "", "")
	if rr.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", rr.Header().Get("X-Content-Type-Options"))
	}
	csp := rr.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-ancestors 'none'") {
		t.Fatalf("CSP = %q", csp)
	}
	if v := rr.Header().Get("Access-Control-Allow-Origin"); v != "" {
		t.Fatalf("unexpected CORS header: %q", v)
	}
}

func TestProcessWideSecurityHeaders(t *testing.T) {
	auth := &AuthConfig{Username: "admin", Password: "s3cret"}
	h := uiTestHandler(t, auth)

	const shellCache = "private, no-cache"
	tests := []struct {
		name       string
		method     string
		path       string
		user, pass string
		wantStatus int
		wantCache  string
	}{
		{name: "api JSON", method: http.MethodGet, path: "/api/counts", user: "admin", pass: "s3cret", wantStatus: http.StatusOK},
		{name: "unauthenticated 401", method: http.MethodGet, path: "/", wantStatus: http.StatusUnauthorized},
		{name: "api 401", method: http.MethodGet, path: "/api/counts", wantStatus: http.StatusUnauthorized},
		{name: "ingest", method: http.MethodPost, path: "/in/open", wantStatus: http.StatusAccepted},
		{name: "healthz", method: http.MethodGet, path: "/healthz", wantStatus: http.StatusOK},
		{name: "readyz", method: http.MethodGet, path: "/readyz", wantStatus: http.StatusOK},
		{name: "index", method: http.MethodGet, path: "/", user: "admin", pass: "s3cret", wantStatus: http.StatusOK, wantCache: shellCache},
		{name: "index.html", method: http.MethodGet, path: "/index.html", user: "admin", pass: "s3cret", wantStatus: http.StatusOK, wantCache: shellCache},
		{name: "theme.js", method: http.MethodGet, path: "/theme.js", user: "admin", pass: "s3cret", wantStatus: http.StatusOK, wantCache: shellCache},
		{name: "favicon.svg", method: http.MethodGet, path: "/favicon.svg", user: "admin", pass: "s3cret", wantStatus: http.StatusOK, wantCache: shellCache},
		{name: "favicon.ico", method: http.MethodGet, path: "/favicon.ico", user: "admin", pass: "s3cret", wantStatus: http.StatusOK, wantCache: shellCache},
		{name: "apple-touch-icon", method: http.MethodGet, path: "/apple-touch-icon.svg", user: "admin", pass: "s3cret", wantStatus: http.StatusOK, wantCache: shellCache},
		{name: "SPA fallback", method: http.MethodGet, path: "/settings", user: "admin", pass: "s3cret", wantStatus: http.StatusOK, wantCache: shellCache},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rr := doUI(h, tt.method, tt.path, nil, tt.user, tt.pass)
			if rr.Code != tt.wantStatus {
				t.Fatalf("%s %s = %d, want %d", tt.method, tt.path, rr.Code, tt.wantStatus)
			}
			if got := rr.Header().Get("X-Content-Type-Options"); got != "nosniff" {
				t.Fatalf("X-Content-Type-Options = %q, want nosniff", got)
			}
			if tt.wantCache != "" {
				if got := rr.Header().Get("Cache-Control"); got != tt.wantCache {
					t.Fatalf("Cache-Control = %q, want %q", got, tt.wantCache)
				}
			}
			for k := range rr.Header() {
				if strings.HasPrefix(strings.ToLower(k), "access-control-allow-") {
					t.Errorf("unexpected CORS header %s: %q", k, rr.Header().Get(k))
				}
			}
		})
	}
}
