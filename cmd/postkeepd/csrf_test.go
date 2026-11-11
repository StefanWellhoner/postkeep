package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rs/zerolog"
)

func csrfTestHandler() http.Handler {
	mux := http.NewServeMux()
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux.Handle("/api/ok", ok)
	mux.Handle("GET /api/events", ok)
	mux.Handle("/in/hook", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
	}))
	return requireAPICSRF(mux)
}

func doCSRF(h http.Handler, method, path string, header http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	for k, vs := range header {
		req.Header[k] = append([]string(nil), vs...)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func csrfHeaders(site, request string) http.Header {
	h := make(http.Header)
	if site != "" {
		h.Set("Sec-Fetch-Site", site)
	}
	if request != "" {
		h.Set(csrfRequestHeader, request)
	}
	return h
}

func TestAPICSRF(t *testing.T) {
	h := csrfTestHandler()
	methods := []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete}

	t.Run("cross-site with header is 403", func(t *testing.T) {
		rr := doCSRF(h, http.MethodPost, "/api/ok", csrfHeaders("cross-site", "1"))
		assertForbidden(t, rr)
	})
	t.Run("same-site with header is 403", func(t *testing.T) {
		rr := doCSRF(h, http.MethodPost, "/api/ok", csrfHeaders("same-site", "1"))
		assertForbidden(t, rr)
	})
	t.Run("same-origin with header is 200", func(t *testing.T) {
		rr := doCSRF(h, http.MethodPost, "/api/ok", csrfHeaders("same-origin", "1"))
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rr.Code, rr.Body.Bytes())
		}
	})
	t.Run("none with header is 200", func(t *testing.T) {
		rr := doCSRF(h, http.MethodPost, "/api/ok", csrfHeaders("none", "1"))
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rr.Code, rr.Body.Bytes())
		}
	})
	t.Run("absent Sec-Fetch-Site with header is 200", func(t *testing.T) {
		rr := doCSRF(h, http.MethodPost, "/api/ok", csrfHeaders("", "1"))
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rr.Code, rr.Body.Bytes())
		}
	})
	t.Run("unknown Sec-Fetch-Site with header is 403", func(t *testing.T) {
		rr := doCSRF(h, http.MethodPost, "/api/ok", csrfHeaders("weird", "1"))
		assertForbidden(t, rr)
	})

	for _, method := range methods {
		t.Run("missing header is 403 "+method, func(t *testing.T) {
			rr := doCSRF(h, method, "/api/ok", csrfHeaders("same-origin", ""))
			assertForbidden(t, rr)
		})
		t.Run("missing header and site is 403 "+method, func(t *testing.T) {
			rr := doCSRF(h, method, "/api/ok", nil)
			assertForbidden(t, rr)
		})
	}

	t.Run("GET is unaffected", func(t *testing.T) {
		rr := doCSRF(h, http.MethodGet, "/api/events", csrfHeaders("cross-site", ""))
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200: %s", rr.Code, rr.Body.Bytes())
		}
	})
	t.Run("HEAD is unaffected", func(t *testing.T) {
		rr := doCSRF(h, http.MethodHead, "/api/events", csrfHeaders("cross-site", ""))
		if rr.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200", rr.Code)
		}
	})
	t.Run("OPTIONS is unaffected", func(t *testing.T) {
		// The stub route is GET-only, so OPTIONS is 405 from the mux, not 403.
		rr := doCSRF(h, http.MethodOptions, "/api/events", csrfHeaders("cross-site", ""))
		if rr.Code == http.StatusForbidden {
			t.Fatalf("OPTIONS was rejected by CSRF: %d %s", rr.Code, rr.Body.Bytes())
		}
	})
	t.Run("/in is unaffected", func(t *testing.T) {
		rr := doCSRF(h, http.MethodPost, "/in/hook", csrfHeaders("cross-site", ""))
		if rr.Code != http.StatusAccepted {
			t.Fatalf("status = %d, want 202: %s", rr.Code, rr.Body.Bytes())
		}
	})
}

func TestAPICSRFAfterBasicAuth(t *testing.T) {
	wrap, err := AuthConfig{Username: "admin", Password: "s3cret"}.middleware(zerolog.Nop())
	if err != nil || wrap == nil {
		t.Fatalf("middleware: %v %v", wrap == nil, err)
	}
	h := wrap(csrfTestHandler())

	rr := doCSRF(h, http.MethodPost, "/api/ok", csrfHeaders("same-origin", "1"))
	if rr.Code != http.StatusUnauthorized {
		t.Fatalf("no creds: status = %d, want 401: %s", rr.Code, rr.Body.Bytes())
	}

	req := httptest.NewRequest(http.MethodPost, "/api/ok", nil)
	req.SetBasicAuth("admin", "s3cret")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("creds without header: status = %d, want 403: %s", rec.Code, rec.Body.Bytes())
	}

	req = httptest.NewRequest(http.MethodPost, "/api/ok", nil)
	req.SetBasicAuth("admin", "s3cret")
	req.Header.Set(csrfRequestHeader, "1")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("creds with header: status = %d, want 200: %s", rec.Code, rec.Body.Bytes())
	}
}

func assertForbidden(t *testing.T, rr *httptest.ResponseRecorder) {
	t.Helper()
	if rr.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rr.Code, rr.Body.Bytes())
	}
	if ct := rr.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("Content-Type = %q, want application/json", ct)
	}
	var got timelineErrorJSON
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatalf("decode error: %v\n%s", err, rr.Body.Bytes())
	}
	if got.Error != "forbidden" {
		t.Fatalf("error = %q, want forbidden", got.Error)
	}
}
