package main

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestServeReadyz(t *testing.T) {
	tests := []struct {
		name  string
		check func(context.Context) error
		want  int
		body  string
	}{
		{name: "nil check", want: http.StatusServiceUnavailable, body: "not ready\n"},
		{
			name:  "not ready",
			check: func(context.Context) error { return errors.New("migrations pending") },
			want:  http.StatusServiceUnavailable,
			body:  "not ready: migrations pending\n",
		},
		{
			name:  "ready",
			check: func(context.Context) error { return nil },
			want:  http.StatusOK,
			body:  "ok\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rr := httptest.NewRecorder()
			serveReadyz(tt.check).ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "/readyz", nil))
			if rr.Code != tt.want {
				t.Fatalf("status = %d, want %d", rr.Code, tt.want)
			}
			if got := rr.Body.String(); got != tt.body {
				t.Fatalf("body = %q, want %q", got, tt.body)
			}
			if ct := rr.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/plain") {
				t.Fatalf("Content-Type = %q", ct)
			}
		})
	}
}

func TestServeHealthz(t *testing.T) {
	rr := httptest.NewRecorder()
	serveHealthz(rr, httptest.NewRequest(http.MethodGet, "/healthz", nil))
	if rr.Code != http.StatusOK || rr.Body.String() != "ok\n" {
		t.Fatalf("healthz = %d %q", rr.Code, rr.Body.String())
	}
}
