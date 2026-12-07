package main

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/internal/redact"
)

func TestLoadConfigRedactHeaders(t *testing.T) {
	t.Setenv("POSTKEEP_AUTH_USERNAME", "admin")
	t.Setenv("POSTKEEP_AUTH_PASSWORD", "test-secret-ok")
	const base = "webhook:\n  endpoints:\n    - name: a\n"
	tests := []struct {
		name    string
		body    string
		env     map[string]string
		want    []string
		wantErr string
	}{
		{name: "unset", body: base, want: []string{}},
		{name: "yaml list", body: "redact_headers: [X-One, x-two]\n" + base, want: []string{"X-One", "x-two"}},
		{name: "yaml block list", body: "redact_headers:\n  - X-One\n" + base, want: []string{"X-One"}},
		{name: "yaml empty list", body: "redact_headers: []\n" + base, want: []string{}},
		{name: "env comma-separated", body: base, env: map[string]string{"POSTKEEP_REDACT_HEADERS": "X-One,X-Two"}, want: []string{"X-One", "X-Two"}},
		{name: "env single", body: base, env: map[string]string{"POSTKEEP_REDACT_HEADERS": "X-One"}, want: []string{"X-One"}},
		{name: "env trims space and drops empties", body: base, env: map[string]string{"POSTKEEP_REDACT_HEADERS": " X-One , ,x-two,"}, want: []string{"X-One", "x-two"}},
		{name: "env empty", body: base, env: map[string]string{"POSTKEEP_REDACT_HEADERS": ""}, want: []string{}},
		{name: "env overrides the file", body: "redact_headers: [X-File]\n" + base, env: map[string]string{"POSTKEEP_REDACT_HEADERS": "X-Env"}, want: []string{"X-Env"}},
		{name: "toml", body: "redact_headers = [\"X-One\"]\n[[webhook.endpoints]]\nname = \"a\"\n", want: []string{"X-One"}},
		{name: "invalid name in file", body: "redact_headers: [\"X Bad\"]\n" + base, wantErr: `redact_headers: "X Bad" is not a valid HTTP header name`},
		{name: "invalid name in env", body: base, env: map[string]string{"POSTKEEP_REDACT_HEADERS": "X-Ok,bad:name"}, wantErr: `"bad:name" is not a valid HTTP header name`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			file := "c.yaml"
			if strings.HasPrefix(tt.name, "toml") {
				file = "c.toml"
			}
			c, err := loadConfig(writeConfig(t, file, tt.body))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Equal(c.RedactHeaders, tt.want) {
				t.Fatalf("RedactHeaders = %#v, want %#v", c.RedactHeaders, tt.want)
			}
		})
	}
}

// TestConfigRedactorIsAddOnly checks that no configuration can switch a
// default off: an empty list, the defaults repeated, and unrelated names all
// leave every default redacted, in any case.
func TestConfigRedactorIsAddOnly(t *testing.T) {
	const leak = "pk74-config-secret"
	tests := []struct {
		name    string
		cfg     []string
		extra   string // a header that must additionally be redacted
		visible string // a header that must stay visible
	}{
		{name: "no config"},
		{name: "empty list", cfg: []string{}},
		{name: "only unrelated names", cfg: []string{"X-Other"}, extra: "x-other", visible: "X-Not-Configured"},
		{name: "defaults repeated in other cases", cfg: []string{"authorization", "COOKIE", "Stripe-Signature"}},
		{name: "added header in mixed case", cfg: []string{"X-Custom-Secret"}, extra: "x-CUSTOM-secret", visible: "X-Custom-Public"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rd := Config{RedactHeaders: tt.cfg}.redactor()
			in := map[string]string{}
			for _, d := range redact.DefaultHeaders() {
				if !strings.HasPrefix(strings.ToLower(d), "x-hub-signature") {
					in[strings.ToUpper(d)] = leak
					in[strings.ToLower(d)] = leak
				}
			}
			if tt.extra != "" {
				in[tt.extra] = leak
			}
			if tt.visible != "" {
				in[tt.visible] = "visible"
			}
			for k, v := range rd.Headers(in) {
				want := redact.HeaderValue
				if k == tt.visible {
					want = "visible"
				}
				if v != want {
					t.Errorf("%s = %q, want %q", k, v, want)
				}
			}
		})
	}
}

// TestPostkeepdRedactHeadersEnvEndToEnd runs postkeepd with
// POSTKEEP_REDACT_HEADERS set and checks the timeline for a configured
// header, a default, and a normal header. The event list must omit headers
// and must not leak secrets (PK-87).
func TestPostkeepdRedactHeadersEnvEndToEnd(t *testing.T) {
	const leak = "pk74-e2e-secret"
	t.Setenv("POSTKEEP_REDACT_HEADERS", "x-custom-secret, X-Other-Secret")
	base, _, stop := startServer(t, "    - name: gh\n")

	req, err := http.NewRequest(http.MethodPost, base+"/in/gh", strings.NewReader(`{"a":1}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Custom-Secret", leak+"-custom") // lower-case in env, canonical on the wire
	req.Header.Set("X-OTHER-SECRET", leak+"-other")
	req.Header.Set("X-Gitlab-Token", leak+"-gitlab")
	req.Header.Set("X-Public", "visible")
	if resp := mustDo(t, req); resp != http.StatusAccepted {
		t.Fatalf("ingest status = %d", resp)
	}

	// The event list (PK-87) omits headers entirely; the timeline still
	// returns redacted headers (PK-74). Neither body may leak secrets.
	t.Run("/api/events", func(t *testing.T) {
		resp, err := http.Get(base + "/api/events")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d err = %v: %s", resp.StatusCode, err, raw)
		}
		if strings.Contains(string(raw), leak) {
			t.Fatalf("secret leaked from /api/events:\n%s", raw)
		}
		if _, hasHeaders := jsonRawField(t, raw, "headers"); hasHeaders {
			t.Fatalf("list payload included a headers field: %s", raw)
		}
		var list eventsListJSON
		if err := json.Unmarshal(raw, &list); err != nil || len(list.Events) != 1 {
			t.Fatalf("decode list: %v %s", err, raw)
		}
		if list.Events[0].Method != http.MethodPost || list.Events[0].Path != "/in/gh" {
			t.Fatalf("method/path = %q %q, want POST /in/gh", list.Events[0].Method, list.Events[0].Path)
		}
	})
	t.Run("/api/events/1/timeline", func(t *testing.T) {
		resp, err := http.Get(base + "/api/events/1/timeline")
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		raw, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("status = %d err = %v: %s", resp.StatusCode, err, raw)
		}
		if strings.Contains(string(raw), leak) {
			t.Fatalf("secret leaked from timeline:\n%s", raw)
		}
		var doc struct {
			Event struct{ Headers map[string]string }
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(err)
		}
		hdrs := doc.Event.Headers
		for _, h := range []string{"X-Custom-Secret", "X-Other-Secret", "X-Gitlab-Token"} {
			if hdrs[h] != redact.HeaderValue {
				t.Errorf("%s = %q, want %q (headers %v)", h, hdrs[h], redact.HeaderValue, hdrs)
			}
		}
		if hdrs["X-Public"] != "visible" {
			t.Errorf("X-Public = %q, want visible", hdrs["X-Public"])
		}
	})
	if err := stop(); err != nil {
		t.Fatal(err)
	}
}

func mustDo(t *testing.T, req *http.Request) int {
	t.Helper()
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp.StatusCode
}
