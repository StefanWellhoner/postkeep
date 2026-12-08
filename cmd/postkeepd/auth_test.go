package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

func testAuthHandler(t *testing.T) http.Handler {
	t.Helper()
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	mux := http.NewServeMux()
	for _, p := range []string{"/api/events/1/timeline", "/ui/", "/in/gh", "/healthz", "/readyz", "/metrics"} {
		mux.Handle(p, ok)
	}
	wrap, err := AuthConfig{Username: "admin", Password: "s3cret"}.middleware(zerolog.Nop())
	if err != nil || wrap == nil {
		t.Fatalf("middleware: %v %v", wrap == nil, err)
	}
	return wrap(mux)
}

func TestBasicAuthMiddleware(t *testing.T) {
	h := testAuthHandler(t)
	tests := []struct {
		name       string
		path       string
		user, pass string
		creds      bool
		want       int
	}{
		{"api without creds", "/api/events/1/timeline", "", "", false, http.StatusUnauthorized},
		{"api with creds", "/api/events/1/timeline", "admin", "s3cret", true, http.StatusOK},
		{"api wrong password", "/api/events/1/timeline", "admin", "nope", true, http.StatusUnauthorized},
		{"api wrong username", "/api/events/1/timeline", "root", "s3cret", true, http.StatusUnauthorized},
		{"api empty creds", "/api/events/1/timeline", "", "", true, http.StatusUnauthorized},
		{"ui without creds", "/ui/", "", "", false, http.StatusUnauthorized},
		{"ui with creds", "/ui/", "admin", "s3cret", true, http.StatusOK},
		{"unknown path without creds", "/other", "", "", false, http.StatusUnauthorized},
		{"ingest unaffected", "/in/gh", "", "", false, http.StatusOK},
		{"healthz unaffected", "/healthz", "", "", false, http.StatusOK},
		{"readyz unaffected", "/readyz", "", "", false, http.StatusOK},
		{"metrics unaffected", "/metrics", "", "", false, http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			if tt.creds {
				req.SetBasicAuth(tt.user, tt.pass)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != tt.want {
				t.Fatalf("status = %d, want %d", rec.Code, tt.want)
			}
			ch := rec.Header().Get("WWW-Authenticate")
			if tt.want == http.StatusUnauthorized && !strings.HasPrefix(ch, "Basic realm=") {
				t.Fatalf("WWW-Authenticate = %q", ch)
			}
			if tt.want != http.StatusUnauthorized && ch != "" {
				t.Fatalf("unexpected WWW-Authenticate %q", ch)
			}
		})
	}
}

func TestAuthConfigValidate(t *testing.T) {
	tests := []struct {
		name string
		cfg  AuthConfig
		want error
	}{
		{"unset", AuthConfig{}, errAuthNotConfigured},
		{"no password", AuthConfig{Username: "a"}, errAuthNotConfigured},
		{"no username", AuthConfig{Password: "p"}, errAuthNotConfigured},
		{"colon in username", AuthConfig{Username: "a:b", Password: "p"}, errAuthBadUsername},
		{"ok", AuthConfig{Username: "a", Password: "p"}, nil},
		{"whitespace password", AuthConfig{Username: "a", Password: "   "}, errAuthNotConfigured},
		{"whitespace username", AuthConfig{Username: "  ", Password: "p"}, errAuthNotConfigured},
		{"explicitly disabled", AuthConfig{Disabled: true}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := tt.cfg.validate(); !errors.Is(got, tt.want) {
				t.Fatalf("validate() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAuthMiddlewareLogs(t *testing.T) {
	var buf bytes.Buffer
	log := zerolog.New(&buf)
	wrap, err := AuthConfig{Disabled: true, Username: "admin", Password: "topsecret"}.middleware(log)
	if err != nil || wrap != nil {
		t.Fatalf("disabled: wrap=%v err=%v", wrap != nil, err)
	}
	if !strings.Contains(buf.String(), `"level":"warn"`) || !strings.Contains(buf.String(), "DISABLED") {
		t.Fatalf("no disabled warning: %s", buf.String())
	}
	buf.Reset()
	if _, err := (AuthConfig{Username: "admin", Password: "topsecret"}).middleware(log); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(buf.String(), "topsecret") {
		t.Fatalf("password leaked in log: %s", buf.String())
	}
}

func TestLoadConfigAuth(t *testing.T) {
	const endpoints = "webhook:\n  endpoints:\n    - name: a\n"
	t.Run("file", func(t *testing.T) {
		c, err := loadConfig(writeConfig(t, "c.yaml", "auth:\n  username: admin\n  password: pw\n"+endpoints))
		if err != nil || c.Auth != (AuthConfig{Username: "admin", Password: "pw"}) {
			t.Fatalf("auth = %+v, err %v", c.Auth, err)
		}
	})
	t.Run("env", func(t *testing.T) {
		t.Setenv("POSTKEEP_AUTH_USERNAME", "envuser")
		t.Setenv("POSTKEEP_AUTH_PASSWORD", "envpass")
		c, err := loadConfig(writeConfig(t, "c.yaml", endpoints))
		if err != nil || c.Auth != (AuthConfig{Username: "envuser", Password: "envpass"}) {
			t.Fatalf("auth = %+v, err %v", c.Auth, err)
		}
	})
	t.Run("disabled via env", func(t *testing.T) {
		t.Setenv("POSTKEEP_AUTH_DISABLED", "true")
		c, err := loadConfig(writeConfig(t, "c.yaml", endpoints))
		if err != nil || !c.Auth.Disabled {
			t.Fatalf("auth = %+v, err %v", c.Auth, err)
		}
	})
}

func TestRunRefusesUnconfiguredAuth(t *testing.T) {
	p := writeConfig(t, "c.yaml", fmt.Sprintf("db: %q\nwebhook:\n  endpoints:\n    - name: a\n",
		filepath.Join(t.TempDir(), "x.db")))
	err := run(context.Background(), []string{"-config", p}, io.Discard, func(string) { t.Error("started") })
	if err == nil || !strings.Contains(err.Error(), "auth is not configured") {
		t.Fatalf("err = %v", err)
	}
}

// End to end: the real server answers 401 on /api without credentials while
// ingest and health stay open.
func TestPostkeepdBasicAuthEndToEnd(t *testing.T) {
	base, _, _ := startServerWith(t, "    - name: open\n", "auth:\n  username: admin\n  password: s3cret\n")

	do := func(method, path, user, pass string, creds bool) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, base+path, strings.NewReader("hi"))
		if err != nil {
			t.Fatal(err)
		}
		if creds {
			req.SetBasicAuth(user, pass)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}

	resp := do(http.MethodGet, "/api/events/1/timeline", "", "", false)
	if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") == "" {
		t.Fatalf("no creds: %d %v", resp.StatusCode, resp.Header)
	}
	if resp := do(http.MethodGet, "/api/events/1/timeline", "admin", "wrong", true); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong creds: %d", resp.StatusCode)
	}
	// Authenticated: reaches the timeline handler (no such event yet => 404).
	if resp := do(http.MethodGet, "/api/events/1/timeline", "admin", "s3cret", true); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("with creds: %d", resp.StatusCode)
	}
	if resp := do(http.MethodPost, "/in/open", "", "", false); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("ingest: %d", resp.StatusCode)
	}
	if resp := do(http.MethodGet, "/healthz", "", "", false); resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz: %d", resp.StatusCode)
	}
	if resp := do(http.MethodGet, "/readyz", "", "", false); resp.StatusCode != http.StatusOK {
		t.Fatalf("readyz: %d", resp.StatusCode)
	}
	if resp := do(http.MethodGet, "/metrics", "", "", false); resp.StatusCode != http.StatusOK {
		t.Fatalf("metrics: %d", resp.StatusCode)
	}
}

func TestIsPublicPathUsesCleanedPath(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"/healthz", true},
		{"/readyz", true},
		{"/metrics", true},
		{"/in", true},
		{"/in/", true},
		{"/in/open", true},
		{"/in/../x", false},
		{"/in/../settings", false},
		{"/in/../../etc/passwd", false},
		{"/in/../healthz", true},
		{"/in/../readyz", true},
		{"/in/../metrics", true},
		{"/in/../in/open", true},
		{"/settings", false},
		{"/api/events", false},
		{"/", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := isPublicPath(tt.path); got != tt.want {
			t.Errorf("isPublicPath(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}

	// A raw /in/../settings path must 401 (the mux must not see it as public
	// and redirect before auth runs).
	h := testAuthHandler(t)
	req := httptest.NewRequest(http.MethodGet, "/settings", nil)
	req.URL.Path = "/in/../settings"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /in/../settings = %d, want 401", rec.Code)
	}

	req = httptest.NewRequest(http.MethodGet, "/x", nil)
	req.URL.Path = "/in/../x"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("GET /in/../x = %d, want 401", rec.Code)
	}

	// /in/../in/gh is still public. The mux may 307 to the cleaned
	// path; the important part is that auth does not 401.
	req = httptest.NewRequest(http.MethodGet, "/in/gh", nil)
	req.URL.Path = "/in/../in/gh"
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code == http.StatusUnauthorized {
		t.Fatalf("GET /in/../in/gh = %d, want no auth challenge", rec.Code)
	}
}
