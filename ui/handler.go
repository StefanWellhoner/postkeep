package ui

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"path"
	"strconv"
	"strings"
)

const hashedCacheControl = "public, max-age=31536000, immutable"

// Handler returns an HTTP handler that serves the embedded web UI.
// Hashed Vite assets are cached immutably and gzipped when the client
// accepts it; index.html and unknown non-API routes (the SPA fallback)
// are served with Cache-Control: no-cache. Paths under /api, /in,
// /healthz and /metrics are not served by this handler so the daemon
// mux can keep those routes.
func Handler() (http.Handler, error) {
	fsys, err := FS()
	if err != nil {
		return nil, err
	}
	return newHandler(fsys), nil
}

type handler struct {
	fsys fs.FS
}

func newHandler(fsys fs.FS) http.Handler {
	return handler{fsys: fsys}
}

func (h handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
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
	if strings.HasSuffix(p, "/") {
		// No directory listings, and no implicit index.html in subdirectories.
		http.NotFound(w, r)
		return
	}
	info, err := fs.Stat(h.fsys, rel)
	if err == nil {
		if info.IsDir() {
			http.NotFound(w, r)
			return
		}
		h.serveFile(w, r, rel)
		return
	}
	if isStaticAsset(rel) {
		http.NotFound(w, r)
		return
	}
	h.serveFile(w, r, "index.html")
}

func (h handler) serveFile(w http.ResponseWriter, r *http.Request, name string) {
	f, err := h.fsys.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	data, err := io.ReadAll(f)
	if err != nil {
		http.Error(w, "internal server error", http.StatusInternalServerError)
		return
	}

	typ := contentType(name)
	w.Header().Set("Content-Type", typ)
	if name == "index.html" || !isHashedAsset(name) {
		w.Header().Set("Cache-Control", "no-cache")
	} else {
		w.Header().Set("Cache-Control", hashedCacheControl)
	}

	if compressible(name) {
		w.Header().Set("Vary", "Accept-Encoding")
		if acceptsGzip(r) {
			var buf bytes.Buffer
			gz := gzip.NewWriter(&buf)
			if _, err := gz.Write(data); err != nil {
				http.Error(w, "internal server error", http.StatusInternalServerError)
				return
			}
			if err := gz.Close(); err != nil {
				http.Error(w, "internal server error", http.StatusInternalServerError)
				return
			}
			data = buf.Bytes()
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
// catch-all mux pattern cannot swallow /api, ingest, health or metrics.
func reservedPath(p string) bool {
	return p == "/api" || strings.HasPrefix(p, "/api/") ||
		p == "/in" || strings.HasPrefix(p, "/in/") ||
		p == "/healthz" || p == "/metrics"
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
