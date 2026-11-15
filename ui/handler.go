package ui

import (
	"bytes"
	"compress/gzip"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
)

const (
	hashedCacheControl = "private, max-age=31536000, immutable"
	shellCacheControl  = "private, no-cache"
)

// contentSecurityPolicy is sent on every UI response. The theme boot
// script lives in /theme.js so script-src can stay at 'self' with no
// hash or nonce. style-src-attr allows React style={...} attributes;
// style elements still have to come from 'self'.
const contentSecurityPolicy = "default-src 'self'; script-src 'self'; style-src 'self'; style-src-attr 'unsafe-inline'; img-src 'self' data:; font-src 'self'; connect-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'"

// Handler returns an HTTP handler that serves the embedded web UI.
// Hashed Vite assets are cached privately and immutably, and gzipped
// when the client accepts it (gzip is precomputed at init). index.html,
// /theme.js, favicons, and unknown non-API routes (the SPA fallback)
// are served with Cache-Control: private, no-cache. Paths under /api,
// /in, /healthz, /readyz and /metrics are not served by this handler so the
// daemon mux can keep those routes.
func Handler() (http.Handler, error) {
	fsys, err := FS()
	if err != nil {
		return nil, err
	}
	h, err := loadHandler(fsys)
	if err != nil {
		return nil, err
	}
	return h, nil
}

type cachedFile struct {
	raw, gz []byte
	typ     string
}

type handler struct {
	fsys  fs.FS
	files map[string]cachedFile
}

func newHandler(fsys fs.FS) http.Handler {
	h, err := loadHandler(fsys)
	if err != nil {
		panic(err)
	}
	return h
}

func loadHandler(fsys fs.FS) (handler, error) {
	files := make(map[string]cachedFile)
	err := fs.WalkDir(fsys, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		data, err := fs.ReadFile(fsys, name)
		if err != nil {
			return err
		}
		cf := cachedFile{raw: data, typ: contentType(name)}
		if compressible(name) {
			var buf bytes.Buffer
			gz, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
			if err != nil {
				return err
			}
			if _, err := gz.Write(data); err != nil {
				return err
			}
			if err := gz.Close(); err != nil {
				return err
			}
			cf.gz = buf.Bytes()
		}
		files[name] = cf
		return nil
	})
	if err != nil {
		return handler{}, err
	}
	return handler{fsys: fsys, files: files}, nil
}

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", contentSecurityPolicy)
}

func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	setSecurityHeaders(w)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p, ok := requestPath(r.URL.Path)
	if !ok || reservedPath(p) {
		http.NotFound(w, r)
		return
	}
	rel := strings.TrimPrefix(p, "/")
	if rel == "" {
		h.serveFile(w, r, "index.html")
		return
	}
	if _, ok := h.files[rel]; ok {
		h.serveFile(w, r, rel)
		return
	}
	// requestPath already strips a trailing slash, so /settings/ is
	// treated as /settings and falls through to the SPA. /assets/ becomes
	// /assets, which is a directory and 404s here (no listings).
	if info, err := fs.Stat(h.fsys, rel); err == nil && info.IsDir() {
		http.NotFound(w, r)
		return
	}
	if isStaticAsset(rel) {
		http.NotFound(w, r)
		return
	}
	h.serveFile(w, r, "index.html")
}

func (h handler) serveFile(w http.ResponseWriter, r *http.Request, name string) {
	f, ok := h.files[name]
	if !ok {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", f.typ)
	if name == "index.html" || !isHashedAsset(name) {
		w.Header().Set("Cache-Control", shellCacheControl)
	} else {
		w.Header().Set("Cache-Control", hashedCacheControl)
	}

	data := f.raw
	if f.gz != nil {
		w.Header().Set("Vary", "Accept-Encoding")
		if acceptsGzip(r) {
			data = f.gz
			w.Header().Set("Content-Encoding", "gzip")
		}
	}

	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(data)
}

func requestPath(p string) (string, bool) {
	if p == "" {
		p = "/"
	}
	if strings.Contains(p, "\x00") || !strings.HasPrefix(p, "/") {
		return "", false
	}
	cleaned := path.Clean(p)
	if !strings.HasPrefix(cleaned, "/") || strings.Contains(cleaned, "\x00") {
		return "", false
	}
	return cleaned, true
}

// reservedPath reports routes the daemon owns. The handler 404s them so a
// catch-all mux pattern cannot swallow /api, ingest, health, readiness or metrics.
func reservedPath(p string) bool {
	return p == "/api" || strings.HasPrefix(p, "/api/") ||
		p == "/in" || strings.HasPrefix(p, "/in/") ||
		p == "/healthz" || p == "/readyz" || p == "/metrics"
}

// isHashedAsset reports files under assets/. Vite puts content-hashed
// filenames there (the hash itself may contain a hyphen, e.g. index-uybk2f-4.js).
func isHashedAsset(name string) bool {
	dir, file := path.Split(name)
	return path.Clean(dir) == "assets" && file != "" && !strings.Contains(file, "/")
}

// isStaticAsset reports a path that should 404 when missing rather than
// falling back to index.html (so a missing JS/CSS file is not executed as HTML).
// Client routes have no file extension.
func isStaticAsset(name string) bool {
	return path.Ext(name) != ""
}

func compressible(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".js", ".mjs", ".cjs", ".css", ".html", ".svg", ".json", ".txt", ".map", ".xml":
		return true
	default:
		return false
	}
}

func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		part = strings.TrimSpace(part)
		name, params, _ := strings.Cut(part, ";")
		if !strings.EqualFold(strings.TrimSpace(name), "gzip") &&
			!strings.EqualFold(strings.TrimSpace(name), "x-gzip") {
			continue
		}
		if encodingQ(params) == 0 {
			return false
		}
		return true
	}
	return false
}

func encodingQ(params string) float64 {
	for _, p := range strings.Split(params, ";") {
		p = strings.TrimSpace(p)
		k, v, ok := strings.Cut(p, "=")
		if !ok || strings.TrimSpace(k) != "q" {
			continue
		}
		v = strings.TrimSpace(v)
		if v == "0" || strings.HasPrefix(v, "0.0") {
			return 0
		}
	}
	return 1
}

func contentType(name string) string {
	switch strings.ToLower(path.Ext(name)) {
	case ".html":
		return "text/html; charset=utf-8"
	case ".js", ".mjs", ".cjs":
		return "text/javascript; charset=utf-8"
	case ".css":
		return "text/css; charset=utf-8"
	case ".svg":
		return "image/svg+xml"
	case ".json", ".map":
		return "application/json"
	case ".txt":
		return "text/plain; charset=utf-8"
	case ".ico":
		return "image/x-icon"
	case ".png":
		return "image/png"
	case ".jpg", ".jpeg":
		return "image/jpeg"
	case ".gif":
		return "image/gif"
	case ".webp":
		return "image/webp"
	case ".woff":
		return "font/woff"
	case ".woff2":
		return "font/woff2"
	default:
		return "application/octet-stream"
	}
}
