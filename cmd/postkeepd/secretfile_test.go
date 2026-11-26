package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source/webhook"
)

// secretFileValue is the secret written to secret_file in these tests. It is
// distinctive so a leak into an error or a log line is easy to spot.
const secretFileValue = "pk95-file-secret-9f3c1e"

func writeSecret(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "github")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestEndpointSecretFile covers the PK-95 secret / secret_file rules.
func TestEndpointSecretFile(t *testing.T) {
	t.Setenv("POSTKEEP_AUTH_USERNAME", "admin")
	t.Setenv("POSTKEEP_AUTH_PASSWORD", "test-secret-ok")
	const head = "listen: :8080\ndb: x.db\nwebhook:\n  endpoints:\n    - name: gh\n"
	tests := []struct {
		name       string
		secret     string // inline secret; "" = not set
		file       *string
		missing    bool // point secret_file at a path that does not exist
		wantSecret string
		wantErr    error  // errors.Is target, if any
		wantInErr  string // substring the error must contain
	}{
		{name: "secret only", secret: secretFileValue, wantSecret: secretFileValue},
		{name: "file only", file: ptr(secretFileValue), wantSecret: secretFileValue},
		{name: "trailing newline stripped", file: ptr(secretFileValue + "\n"), wantSecret: secretFileValue},
		{name: "trailing CRLF stripped", file: ptr(secretFileValue + "\r\n"), wantSecret: secretFileValue},
		{name: "only one trailing newline stripped", file: ptr(secretFileValue + "\n\n"), wantSecret: secretFileValue + "\n"},
		{name: "neither is an open endpoint", wantSecret: ""},
		{
			name: "both", secret: secretFileValue, file: ptr(secretFileValue),
			wantErr: errSecretAndSecretFile, wantInErr: "webhook.endpoints[gh].secret_file",
		},
		{name: "empty file", file: ptr(""), wantErr: errEmptySecretFile, wantInErr: "webhook.endpoints[gh].secret_file"},
		{name: "newline only file", file: ptr("\n"), wantErr: errEmptySecretFile, wantInErr: "webhook.endpoints[gh].secret_file"},
		{name: "whitespace only file", file: ptr("  \t\n"), wantErr: errEmptySecretFile, wantInErr: "webhook.endpoints[gh].secret_file"},
		{name: "missing file", missing: true, wantErr: os.ErrNotExist, wantInErr: "webhook.endpoints[gh].secret_file"},
		{name: "placeholder in file", file: ptr("change-me\n"), wantErr: errPlaceholderSecret, wantInErr: "webhook.endpoints[gh].secret_file"},
		{name: "placeholder in file any case", file: ptr("ReplaceMe"), wantErr: errPlaceholderSecret, wantInErr: "webhook.endpoints[gh].secret_file"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := head
			if tt.secret != "" {
				body += fmt.Sprintf("      secret: %q\n", tt.secret)
			}
			var path string
			switch {
			case tt.missing:
				path = filepath.Join(t.TempDir(), "nope")
			case tt.file != nil:
				path = writeSecret(t, *tt.file)
			}
			if path != "" {
				body += fmt.Sprintf("      secret_file: %q\n", path)
			}
			c, err := loadConfig(writeConfig(t, "c.yaml", body))
			if tt.wantErr == nil {
				if err != nil {
					t.Fatal(err)
				}
				if got := c.Webhook.Endpoints[0].Secret; got != tt.wantSecret {
					t.Fatalf("secret = %q, want %q", got, tt.wantSecret)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			msg := err.Error()
			if !strings.Contains(msg, tt.wantInErr) {
				t.Fatalf("err = %q, want it to contain %q", msg, tt.wantInErr)
			}
			if (tt.file != nil || tt.missing) && !errors.Is(err, errSecretAndSecretFile) {
				if !strings.Contains(msg, path) {
					t.Fatalf("err = %q, want the secret_file path %q", msg, path)
				}
			}
			for _, leak := range []string{secretFileValue, "change-me", "replaceme"} {
				if strings.Contains(strings.ToLower(msg), strings.ToLower(leak)) {
					t.Fatalf("error leaked the secret value: %q", msg)
				}
			}
		})
	}
}

func ptr(s string) *string { return &s }

// TestSecretFileNotLogged starts postkeepd with a secret_file endpoint at
// debug level, sends a signed and a badly signed request, and checks that
// the secret never reaches the logs.
func TestSecretFileNotLogged(t *testing.T) {
	dir := t.TempDir()
	secretPath := writeSecret(t, secretFileValue+"\n")
	cfg := writeConfig(t, "postkeepd.yaml", fmt.Sprintf(
		"listen: 127.0.0.1:0\ndb: %q\nlog_level: debug\nauth:\n  disabled: true\nwebhook:\n  endpoints:\n    - name: gh\n      secret_file: %q\n",
		filepath.Join(dir, "pk.db"), secretPath))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	addrc := make(chan string, 1)
	errc := make(chan error, 1)
	logs := &syncBuf{}
	go func() { errc <- run(ctx, []string{"-config", cfg}, logs, func(a string) { addrc <- a }) }()
	var addr string
	select {
	case addr = <-addrc:
	case err := <-errc:
		t.Fatalf("run: %v\n%s", err, logs)
	case <-time.After(10 * time.Second):
		t.Fatal("server did not start")
	}

	for _, tc := range []struct {
		sig  string
		want int
	}{
		{sign(secretFileValue, []byte(`{"a":1}`)), http.StatusAccepted},
		{sign("wrong-secret", []byte(`{"a":1}`)), http.StatusUnauthorized},
	} {
		req, _ := http.NewRequest(http.MethodPost, "http://"+addr+"/in/gh", strings.NewReader(`{"a":1}`))
		req.Header.Set(webhook.SignatureHeader, tc.sig)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != tc.want {
			t.Fatalf("status = %d, want %d", resp.StatusCode, tc.want)
		}
	}
	cancel()
	if err := <-errc; err != nil {
		t.Fatalf("stop: %v\n%s", err, logs)
	}
	got := logs.String()
	if !strings.Contains(got, "webhook endpoint ready") {
		t.Fatalf("missing endpoint log line: %s", got)
	}
	if strings.Contains(got, secretFileValue) {
		t.Fatalf("logs leaked the secret_file value:\n%s", got)
	}
}

// TestRunSecretFileErrorsDoNotLeak checks the startup error and stderr for
// bad secret files name the endpoint and path but never the contents.
func TestRunSecretFileErrorsDoNotLeak(t *testing.T) {
	for name, contents := range map[string]string{
		"placeholder": "Change-Me\n",
		"both":        secretFileValue,
	} {
		t.Run(name, func(t *testing.T) {
			p := writeSecret(t, contents)
			extra := ""
			if name == "both" {
				extra = fmt.Sprintf("      secret: %q\n", secretFileValue)
			}
			cfg := writeConfig(t, "c.yaml", fmt.Sprintf(
				"listen: 127.0.0.1:0\ndb: %q\nauth:\n  disabled: true\nwebhook:\n  endpoints:\n    - name: gh\n%s      secret_file: %q\n",
				filepath.Join(t.TempDir(), "pk.db"), extra, p))
			stderr := &syncBuf{}
			err := run(context.Background(), []string{"-config", cfg}, stderr, func(string) { t.Error("started") })
			if err == nil {
				t.Fatal("run succeeded")
			}
			if !strings.Contains(err.Error(), "webhook.endpoints[gh].secret_file") {
				t.Fatalf("err = %v, want the endpoint key", err)
			}
			for _, s := range []string{err.Error(), stderr.String()} {
				low := strings.ToLower(s)
				if strings.Contains(low, "change-me") || strings.Contains(s, secretFileValue) {
					t.Fatalf("secret leaked: %q", s)
				}
			}
		})
	}
}

// TestK3sConfigLoadsWithMountedSecret loads deploy/k3s/postkeepd.yaml the
// way the pod does: auth from env (postkeep-auth) and the webhook secret
// from the mounted postkeepd-webhook-secrets file (PK-95).
func TestK3sConfigLoadsWithMountedSecret(t *testing.T) {
	const mounted = "/etc/postkeepd/secrets/github"
	raw, err := os.ReadFile("../../deploy/k3s/postkeepd.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), mounted) {
		t.Fatalf("deploy/k3s/postkeepd.yaml does not reference %s", mounted)
	}
	t.Setenv("POSTKEEP_AUTH_USERNAME", "admin")
	t.Setenv("POSTKEEP_AUTH_PASSWORD", "test-secret-ok")

	t.Run("secret mounted", func(t *testing.T) {
		body := strings.ReplaceAll(string(raw), mounted, writeSecret(t, secretFileValue+"\n"))
		c, err := loadConfig(writeConfig(t, "postkeepd.yaml", body))
		if err != nil {
			t.Fatal(err)
		}
		if len(c.Webhook.Endpoints) != 1 || c.Webhook.Endpoints[0].Secret != secretFileValue {
			t.Fatalf("endpoints = %d, secret resolved = %t", len(c.Webhook.Endpoints), c.Webhook.Endpoints[0].Secret == secretFileValue)
		}
		if c.Auth.Password != "test-secret-ok" {
			t.Fatal("auth.password did not come from POSTKEEP_AUTH_PASSWORD")
		}
	})
	t.Run("secret not mounted", func(t *testing.T) {
		body := strings.ReplaceAll(string(raw), mounted, filepath.Join(t.TempDir(), "github"))
		_, err := loadConfig(writeConfig(t, "postkeepd.yaml", body))
		if !errors.Is(err, os.ErrNotExist) || !strings.Contains(err.Error(), "webhook.endpoints[github].secret_file") {
			t.Fatalf("err = %v, want a missing secret_file error for github", err)
		}
	})
}
