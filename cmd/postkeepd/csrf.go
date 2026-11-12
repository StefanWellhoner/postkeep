package main

import (
	"net/http"
	"path"
	"strings"
)

// csrfRequestHeader is the custom header browsers cannot set on a
// "simple" cross-site form POST. The UI sends the value "1"; any
// non-empty value is accepted.
const csrfRequestHeader = "X-Postkeep-Request"

// requireAPICSRF rejects state-changing /api requests that look
// cross-site. GET, HEAD and OPTIONS pass through, as do paths outside
// /api (including webhook ingest at /in/{name}).
//
// A mutating /api request must carry a non-empty X-Postkeep-Request
// header. When Sec-Fetch-Site is present it must be same-origin or
// none; cross-site and same-site are rejected. When the header is
// absent (non-browser clients such as curl), the custom header alone
// is enough. Failures return 403 {"error":"forbidden"}.
func requireAPICSRF(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !isMutatingAPIRequest(r) {
			next.ServeHTTP(w, r)
			return
		}
		if r.Header.Get(csrfRequestHeader) == "" || !allowedFetchSite(r.Header.Get("Sec-Fetch-Site")) {
			writeJSONError(w, http.StatusForbidden, "forbidden")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func isMutatingAPIRequest(r *http.Request) bool {
	return isMutatingMethod(r.Method) && isAPIPath(r.URL.Path)
}

func isMutatingMethod(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	default:
		return false
	}
}

func isAPIPath(p string) bool {
	if p == "" {
		return false
	}
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	c := path.Clean(p)
	return c == "/api" || strings.HasPrefix(c, "/api/")
}

// allowedFetchSite reports whether a Sec-Fetch-Site value may proceed.
// An empty value is allowed so non-browser clients can omit the header.
func allowedFetchSite(v string) bool {
	switch strings.ToLower(v) {
	case "", "same-origin", "none":
		return true
	default:
		return false
	}
}
