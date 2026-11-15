package ui

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func testFS() fs.FS {
	return fstest.MapFS{
		"index.html":              {Data: []byte("<!doctype html><title>Postkeep</title>")},
		"favicon.svg":             {Data: []byte("<svg xmlns='http://www.w3.org/2000/svg'></svg>")},
		"robots.txt":              {Data: []byte("User-agent: *\n")},
		"assets/app-a1b2c3d4.js":  {Data: []byte("console.log('app')")},
		"assets/app-a1b2c3d4.css": {Data: []byte("body{color:red}")},
		"assets":                  {Mode: fs.ModeDir},
	}
}

func do(h http.Handler, method, path string, hdr http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	for k, vs := range hdr {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func body(t *testing.T, rr *httptest.ResponseRecorder) string {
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

func TestServeIndexAndHashedAssets(t *testing.T) {
	h := newHandler(testFS())

	rr := do(h, http.MethodGet, "/", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET / = %d, want 200", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	if cc := rr.Header().Get("Cache-Control"); cc != shellCacheControl {
		t.Fatalf("Cache-Control = %q, want private, no-cache", cc)
	}
	if got := body(t, rr); !strings.Contains(got, "Postkeep") {
		t.Fatalf("body = %q", got)
	}

	rr = do(h, http.MethodGet, "/index.html", nil)
	if rr.Code != http.StatusOK || rr.Header().Get("Cache-Control") != shellCacheControl {
		t.Fatalf("GET /index.html = %d %q", rr.Code, rr.Header().Get("Cache-Control"))
	}

	rr = do(h, http.MethodGet, "/assets/app-a1b2c3d4.js", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET hashed js = %d", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "text/javascript; charset=utf-8" {
		t.Fatalf("js Content-Type = %q", ct)
	}
	if cc := rr.Header().Get("Cache-Control"); cc != hashedCacheControl {
		t.Fatalf("js Cache-Control = %q", cc)
	}
	if got := body(t, rr); got != "console.log('app')" {
		t.Fatalf("js body = %q", got)
	}

	rr = do(h, http.MethodGet, "/assets/app-a1b2c3d4.css", nil)
	if rr.Code != http.StatusOK || rr.Header().Get("Content-Type") != "text/css; charset=utf-8" {
		t.Fatalf("css = %d %q", rr.Code, rr.Header().Get("Content-Type"))
	}
	if rr.Header().Get("Cache-Control") != hashedCacheControl {
		t.Fatalf("css Cache-Control = %q", rr.Header().Get("Cache-Control"))
	}

	rr = do(h, http.MethodGet, "/favicon.svg", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("favicon = %d", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "image/svg+xml" {
		t.Fatalf("svg Content-Type = %q", ct)
	}
	if cc := rr.Header().Get("Cache-Control"); cc != shellCacheControl {
		t.Fatalf("unhashed Cache-Control = %q", cc)
	}
}

func TestSPAFallback(t *testing.T) {
	h := newHandler(testFS())
	for _, p := range []string{"/settings", "/settings/", "/events", "/events/", "/jobs/abc", "/jobs/abc/"} {
		rr := do(h, http.MethodGet, p, nil)
		if rr.Code != http.StatusOK {
			t.Fatalf("%s = %d, want 200", p, rr.Code)
		}
		if ct := rr.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
			t.Fatalf("%s Content-Type = %q", p, ct)
		}
		if cc := rr.Header().Get("Cache-Control"); cc != shellCacheControl {
			t.Fatalf("%s Cache-Control = %q", p, cc)
		}
		if got := body(t, rr); !strings.Contains(got, "Postkeep") {
			t.Fatalf("%s body = %q", p, got)
		}
	}

	// Missing static assets must 404, not return index.html.
	rr := do(h, http.MethodGet, "/assets/missing-zzzzzzzz.js", nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("missing js = %d, want 404", rr.Code)
	}
	if strings.Contains(body(t, rr), "Postkeep") {
		t.Fatal("missing js fell back to index.html")
	}
}

func TestReservedPathsNotServed(t *testing.T) {
	h := newHandler(testFS())
	for _, p := range []string{"/api", "/api/events", "/api/nope", "/in/open", "/healthz", "/readyz", "/metrics"} {
		rr := do(h, http.MethodGet, p, nil)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("%s = %d, want 404", p, rr.Code)
		}
		if strings.Contains(body(t, rr), "Postkeep") {
			t.Fatalf("%s served index.html", p)
		}
	}
}

func TestGzipAcceptedAndSkipped(t *testing.T) {
	h := newHandler(testFS())

	rr := do(h, http.MethodGet, "/", http.Header{"Accept-Encoding": []string{"gzip"}})
	if rr.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip, got %q", rr.Header().Get("Content-Encoding"))
	}
	if vary := rr.Header().Get("Vary"); vary != "Accept-Encoding" {
		t.Fatalf("Vary = %q", vary)
	}
	if got := body(t, rr); !strings.Contains(got, "Postkeep") {
		t.Fatalf("gunzipped body = %q", got)
	}

	rr = do(h, http.MethodGet, "/", nil)
	if ce := rr.Header().Get("Content-Encoding"); ce != "" {
		t.Fatalf("no Accept-Encoding: Content-Encoding = %q", ce)
	}
	if vary := rr.Header().Get("Vary"); vary != "Accept-Encoding" {
		t.Fatalf("Vary = %q on compressible response", vary)
	}

	rr = do(h, http.MethodGet, "/", http.Header{"Accept-Encoding": []string{"gzip;q=0"}})
	if ce := rr.Header().Get("Content-Encoding"); ce != "" {
		t.Fatalf("gzip;q=0: Content-Encoding = %q", ce)
	}

	// PNG-like uncompressible files are not gzipped even when asked.
	pngFS := fstest.MapFS{
		"index.html": {Data: []byte("ok")},
		"icon.png":   {Data: []byte("\x89PNG")},
	}
	rr = do(newHandler(pngFS), http.MethodGet, "/icon.png", http.Header{"Accept-Encoding": []string{"gzip"}})
	if rr.Code != http.StatusOK {
		t.Fatalf("png = %d", rr.Code)
	}
	if ce := rr.Header().Get("Content-Encoding"); ce != "" {
		t.Fatalf("png gzipped: %q", ce)
	}
	if rr.Header().Get("Content-Type") != "image/png" {
		t.Fatalf("png Content-Type = %q", rr.Header().Get("Content-Type"))
	}
}

func TestHeadAndMethodNotAllowed(t *testing.T) {
	h := newHandler(testFS())

	get := do(h, http.MethodGet, "/", http.Header{"Accept-Encoding": []string{"gzip"}})
	head := do(h, http.MethodHead, "/", http.Header{"Accept-Encoding": []string{"gzip"}})
	if head.Code != http.StatusOK {
		t.Fatalf("HEAD / = %d", head.Code)
	}
	if head.Body.Len() != 0 {
		t.Fatalf("HEAD body was %d bytes", head.Body.Len())
	}
	if head.Header().Get("Content-Type") != get.Header().Get("Content-Type") {
		t.Fatalf("HEAD Content-Type = %q", head.Header().Get("Content-Type"))
	}
	if head.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("HEAD Content-Encoding = %q", head.Header().Get("Content-Encoding"))
	}
	if head.Header().Get("Content-Length") != get.Header().Get("Content-Length") {
		t.Fatalf("HEAD Content-Length = %q, GET = %q", head.Header().Get("Content-Length"), get.Header().Get("Content-Length"))
	}

	rr := do(h, http.MethodPost, "/", nil)
	if rr.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST / = %d, want 405", rr.Code)
	}
	if allow := rr.Header().Get("Allow"); !strings.Contains(allow, "GET") || !strings.Contains(allow, "HEAD") {
		t.Fatalf("Allow = %q", allow)
	}
}

func TestNoDirectoryListingAndTraversal(t *testing.T) {
	h := newHandler(testFS())
	for _, p := range []string{"/assets", "/assets/"} {
		rr := do(h, http.MethodGet, p, nil)
		if rr.Code != http.StatusNotFound {
			t.Fatalf("%s = %d, want 404 (no listing)", p, rr.Code)
		}
		if strings.Contains(strings.ToLower(body(t, rr)), "app-a1b2c3d4") {
			t.Fatalf("%s listed directory", p)
		}
	}

	// Cleaned traversal that lands outside dist is a 404, not index.html
	// when the resulting path looks like a static file.
	rr := do(h, http.MethodGet, "/assets/../../secret.go", nil)
	if rr.Code != http.StatusNotFound {
		t.Fatalf("traversal = %d, want 404", rr.Code)
	}
}

func TestEmbeddedDistHandler(t *testing.T) {
	h, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	rr := do(h, http.MethodGet, "/", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("embedded GET / = %d", rr.Code)
	}
	if ct := rr.Header().Get("Content-Type"); ct != "text/html; charset=utf-8" {
		t.Fatalf("Content-Type = %q", ct)
	}
	got := body(t, rr)
	if !strings.Contains(got, "Postkeep") || !strings.Contains(got, `id="root"`) {
		t.Fatalf("embedded index unexpected: %s", got)
	}
	if rr.Header().Get("Cache-Control") != shellCacheControl {
		t.Fatalf("Cache-Control = %q", rr.Header().Get("Cache-Control"))
	}
}

func TestIsHashedAsset(t *testing.T) {
	tests := []struct {
		name string
		want bool
	}{
		{"assets/app-a1b2c3d4.js", true},
		{"assets/index-Dc39lC0l.js", true},
		{"assets/vendor-AbCdEf_1.js", true},
		{"assets/index-uybk2f-4.js", true},
		{"index.html", false},
		{"favicon.svg", false},
		{"other/app-a1b2c3d4.js", false},
	}
	for _, tt := range tests {
		if got := isHashedAsset(tt.name); got != tt.want {
			t.Errorf("isHashedAsset(%q) = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestSecurityHeaders(t *testing.T) {
	h := newHandler(testFS())
	paths := []string{"/", "/settings", "/settings/", "/assets/app-a1b2c3d4.js", "/assets/missing-zzzzzzzz.js"}
	for _, p := range paths {
		rr := do(h, http.MethodGet, p, nil)
		if got := rr.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s X-Content-Type-Options = %q", p, got)
		}
		csp := rr.Header().Get("Content-Security-Policy")
		if csp != contentSecurityPolicy {
			t.Errorf("%s CSP = %q", p, csp)
		}
		if !strings.Contains(csp, "frame-ancestors 'none'") {
			t.Errorf("%s CSP missing frame-ancestors 'none': %q", p, csp)
		}
		for _, ac := range []string{
			"Access-Control-Allow-Origin",
			"Access-Control-Allow-Methods",
			"Access-Control-Allow-Headers",
			"Access-Control-Allow-Credentials",
		} {
			if v := rr.Header().Get(ac); v != "" {
				t.Errorf("%s unexpected %s = %q", p, ac, v)
			}
		}
	}

	rr := do(h, http.MethodPost, "/", nil)
	if rr.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("POST / X-Content-Type-Options = %q", rr.Header().Get("X-Content-Type-Options"))
	}
	if !strings.Contains(rr.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("POST / CSP = %q", rr.Header().Get("Content-Security-Policy"))
	}
}

func TestGzipPrecompressed(t *testing.T) {
	h, ok := newHandler(testFS()).(handler)
	if !ok {
		t.Fatal("newHandler did not return handler")
	}
	f, ok := h.files["index.html"]
	if !ok {
		t.Fatal("index.html was not cached")
	}
	if len(f.gz) == 0 {
		t.Fatal("index.html was not precompressed")
	}
	if len(f.raw) == 0 {
		t.Fatal("index.html raw body missing")
	}

	js, ok := h.files["assets/app-a1b2c3d4.js"]
	if !ok || len(js.gz) == 0 {
		t.Fatal("hashed js was not precompressed")
	}

	rr := do(h, http.MethodGet, "/", http.Header{"Accept-Encoding": []string{"gzip"}})
	if rr.Header().Get("Content-Encoding") != "gzip" {
		t.Fatalf("Content-Encoding = %q", rr.Header().Get("Content-Encoding"))
	}
	if got := rr.Body.Bytes(); !bytes.Equal(got, f.gz) {
		t.Fatalf("gzip body was not the precomputed bytes (len %d vs %d)", len(got), len(f.gz))
	}
}

func TestEmbeddedDistSecurityAndTheme(t *testing.T) {
	h, err := Handler()
	if err != nil {
		t.Fatal(err)
	}
	rr := do(h, http.MethodGet, "/", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET / = %d", rr.Code)
	}
	if rr.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("X-Content-Type-Options = %q", rr.Header().Get("X-Content-Type-Options"))
	}
	if !strings.Contains(rr.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("CSP = %q", rr.Header().Get("Content-Security-Policy"))
	}
	got := body(t, rr)
	if strings.Contains(got, "postkeep-theme") && strings.Contains(got, "<script>") && !strings.Contains(got, `src="/theme.js"`) {
		t.Fatalf("index still has an inline theme script: %s", got)
	}
	if !strings.Contains(got, `src="/theme.js"`) {
		t.Fatalf("index missing /theme.js: %s", got)
	}

	rr = do(h, http.MethodGet, "/theme.js", nil)
	if rr.Code != http.StatusOK {
		t.Fatalf("GET /theme.js = %d", rr.Code)
	}
	if rr.Header().Get("Cache-Control") != shellCacheControl {
		t.Fatalf("theme.js Cache-Control = %q", rr.Header().Get("Cache-Control"))
	}
	js := body(t, rr)
	if !strings.Contains(js, "postkeep-theme") {
		t.Fatalf("theme.js unexpected: %s", js)
	}
}
