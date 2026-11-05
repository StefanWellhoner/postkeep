package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeConfig(t *testing.T, name, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadConfig(t *testing.T) {
	tests := []struct {
		name    string
		file    string
		body    string
		env     map[string]string
		wantErr string
		check   func(t *testing.T, c Config)
	}{
		{
			name: "defaults and one endpoint",
			file: "c.yaml",
			body: "webhook:\n  endpoints:\n    - name: a\n",
			check: func(t *testing.T, c Config) {
				if c.Listen != ":8080" || c.DB != "postkeep.db" || c.LogLevel != "info" || c.ShutdownTimeout != 10*time.Second {
					t.Fatalf("defaults: %+v", c)
				}
				if len(c.Webhook.Endpoints) != 1 || c.Webhook.Endpoints[0].Name != "a" {
					t.Fatalf("endpoints: %+v", c.Webhook.Endpoints)
				}
			},
		},
		{
			name: "full yaml",
			file: "c.yaml",
			body: "listen: 127.0.0.1:9000\ndb: /tmp/x.db\nshutdown_timeout: 3s\nwebhook:\n  max_body_bytes: 42\n  endpoints:\n    - name: gh\n      secret: s\n      dedupe_header: X-GitHub-Delivery\n",
			check: func(t *testing.T, c Config) {
				want := EndpointConfig{Name: "gh", Secret: "s", DedupeHeader: "X-GitHub-Delivery"}
				if c.Listen != "127.0.0.1:9000" || c.DB != "/tmp/x.db" || c.ShutdownTimeout != 3*time.Second ||
					c.Webhook.MaxBodyBytes != 42 || c.Webhook.Endpoints[0] != want {
					t.Fatalf("got %+v", c)
				}
			},
		},
		{
			name: "toml works too",
			file: "c.toml",
			body: "listen = \":1\"\n[[webhook.endpoints]]\nname = \"t\"\n",
			check: func(t *testing.T, c Config) {
				if c.Listen != ":1" || c.Webhook.Endpoints[0].Name != "t" {
					t.Fatalf("got %+v", c)
				}
			},
		},
		{
			name: "env overrides",
			file: "c.yaml",
			body: "listen: :1\nwebhook:\n  endpoints:\n    - name: a\n",
			env:  map[string]string{"POSTKEEP_LISTEN": ":2", "POSTKEEP_DB": "env.db", "POSTKEEP_WEBHOOK_MAX_BODY_BYTES": "7"},
			check: func(t *testing.T, c Config) {
				if c.Listen != ":2" || c.DB != "env.db" || c.Webhook.MaxBodyBytes != 7 {
					t.Fatalf("got %+v", c)
				}
			},
		},
		{name: "zero endpoints refused", file: "c.yaml", body: "listen: :1\n", wantErr: "no webhook endpoints"},
		{name: "empty endpoint list refused", file: "c.yaml", body: "webhook:\n  endpoints: []\n", wantErr: "no webhook endpoints"},
		{name: "duplicate names", file: "c.yaml", body: "webhook:\n  endpoints:\n    - name: a\n    - name: a\n", wantErr: "duplicate endpoint"},
		{name: "empty name", file: "c.yaml", body: "webhook:\n  endpoints:\n    - secret: x\n", wantErr: "invalid endpoint name"},
		{name: "bad yaml", file: "c.yaml", body: "listen: [\n", wantErr: "read config"},
		{name: "no file", wantErr: "config file required"},
		{name: "missing file", file: "-", wantErr: "read config"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			var path string
			switch tt.file {
			case "":
			case "-":
				path = filepath.Join(t.TempDir(), "nope.yaml")
			default:
				path = writeConfig(t, tt.file, tt.body)
			}
			c, err := loadConfig(path)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			tt.check(t, c)
		})
	}
}

func TestZeroEndpointsSentinel(t *testing.T) {
	_, err := loadConfig(writeConfig(t, "c.yaml", "db: x.db\n"))
	if !errors.Is(err, errNoEndpoints) {
		t.Fatalf("err = %v", err)
	}
}

func TestExampleConfigLoads(t *testing.T) {
	c, err := loadConfig("../../postkeepd.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Webhook.Endpoints) != 2 {
		t.Fatalf("endpoints: %+v", c.Webhook.Endpoints)
	}
}
