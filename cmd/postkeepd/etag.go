package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strings"
)

// pollCacheControl makes the browser keep a private copy of a polled API
// response but revalidate it on every request, so an unchanged list costs a
// 304 with no body instead of a full JSON payload.
const pollCacheControl = "private, no-cache"

// withETag wraps a polled GET handler (lists, counts, timeline). It buffers
// the response; on 200 it sets a strong ETag derived from the body and
// answers 304 Not Modified when If-None-Match already names it. Any other
// status passes through unchanged and uncached.
//
// The ETag is a body hash, not a write generation: some fields are derived
// from the request time (job display state, events in the last 24 h), so a
// generation counter could serve stale data. See docs/adr/0004.
func withETag(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		rec := &etagRecorder{header: w.Header(), status: http.StatusOK}
		next.ServeHTTP(rec, r)
		if rec.status != http.StatusOK {
			w.WriteHeader(rec.status)
			_, _ = w.Write(rec.body.Bytes())
			return
		}
		tag := bodyETag(rec.body.Bytes())
		h := w.Header()
		h.Set("ETag", tag)
		h.Set("Cache-Control", pollCacheControl)
		if etagMatches(r.Header.Get("If-None-Match"), tag) {
			h.Del("Content-Type")
			h.Del("Content-Length")
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(rec.body.Bytes())
	})
}

// etagRecorder captures status and body; headers go straight to the real
// ResponseWriter's map so the wrapped handler's Content-Type survives.
type etagRecorder struct {
	header      http.Header
	status      int
	wroteHeader bool
	body        bytes.Buffer
}

func (e *etagRecorder) Header() http.Header { return e.header }

func (e *etagRecorder) WriteHeader(status int) {
	if e.wroteHeader {
		return
	}
	e.wroteHeader = true
	e.status = status
}

func (e *etagRecorder) Write(p []byte) (int, error) {
	if !e.wroteHeader {
		e.WriteHeader(http.StatusOK)
	}
	return e.body.Write(p)
}

func bodyETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"` + base64.RawURLEncoding.EncodeToString(sum[:16]) + `"`
}

// etagMatches implements the weak comparison If-None-Match uses (RFC 9110
// §13.1.2): "*" matches, and a W/ prefix is ignored on either side.
func etagMatches(header, tag string) bool {
	if header == "" {
		return false
	}
	want := strings.TrimPrefix(tag, "W/")
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "*" || strings.TrimPrefix(part, "W/") == want {
			return true
		}
	}
	return false
}
