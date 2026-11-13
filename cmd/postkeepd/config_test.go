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
			body: "listen: 127.0.0.1:9000\ndb: /tmp/x.db\nshutdown_timeout: 3s\nwebhook:\n  max_body_bytes: 42\n  signature_tolerance: 2m\n  endpoints:\n    - name: gh\n      secret: s\n      dedupe_header: X-GitHub-Delivery\n",
			check: func(t *testing.T, c Config) {
				want := EndpointConfig{Name: "gh", Secret: "s", DedupeHeader: "X-GitHub-Delivery"}
				if c.Listen != "127.0.0.1:9000" || c.DB != "/tmp/x.db" || c.ShutdownTimeout != 3*time.Second ||
					c.Webhook.MaxBodyBytes != 42 || c.Webhook.SignatureTolerance != 2*time.Minute || c.Webhook.Endpoints[0] != want {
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
			env:  map[string]string{"POSTKEEP_LISTEN": ":2", "POSTKEEP_DB": "env.db", "POSTKEEP_WEBHOOK_MAX_BODY_BYTES": "7", "POSTKEEP_WEBHOOK_SIGNATURE_TOLERANCE": "1m"},
			check: func(t *testing.T, c Config) {
				if c.Listen != ":2" || c.DB != "env.db" || c.Webhook.MaxBodyBytes != 7 || c.Webhook.SignatureTolerance != time.Minute {
					t.Fatalf("got %+v", c)
				}
			},
		},
		{
			name: "no routing section means zero rules",
			file: "c.yaml",
			body: "webhook:\n  endpoints:\n    - name: a\n",
			check: func(t *testing.T, c Config) {
				if len(c.Routing.Rules) != 0 {
					t.Fatalf("rules: %+v", c.Routing.Rules)
				}
			},
		},
		{
			name: "empty rules list ok",
			file: "c.yaml",
			body: "webhook:\n  endpoints:\n    - name: a\nrouting:\n  rules: []\n",
			check: func(t *testing.T, c Config) {
				if len(c.Routing.Rules) != 0 {
					t.Fatalf("rules: %+v", c.Routing.Rules)
				}
			},
		},
		{
			name: "rules with headers",
			file: "c.yaml",
			body: "webhook:\n  endpoints:\n    - name: gh\nrouting:\n  rules:\n" +
				"    - name: push\n      source: webhook\n      endpoint: gh\n      headers:\n        X-GitHub-Event: push\n        \":path\": /in/gh\n      kind: gh.push\n      queue: github\n      max_attempts: 3\n" +
				"    - source: webhook\n      kind: any\n",
			check: func(t *testing.T, c Config) {
				if len(c.Routing.Rules) != 2 {
					t.Fatalf("rules: %+v", c.Routing.Rules)
				}
				r := c.Routing.Rules[0].Rule()
				if r.Name != "push" || r.Source != "webhook" || r.Endpoint != "gh" || r.Kind != "gh.push" ||
					r.Queue != "github" || r.MaxAttempts != 3 || len(r.Headers) != 2 {
					t.Fatalf("rule 0: %+v", r)
				}
				// Viper lowercases map keys; Rule.Matches compares names case-insensitively.
				if r.Headers["x-github-event"] != "push" || r.Headers[":path"] != "/in/gh" {
					t.Fatalf("headers: %+v", r.Headers)
				}
				if r1 := c.Routing.Rules[1]; r1.Queue != "" || r1.Endpoint != "" || r1.Headers != nil {
					t.Fatalf("rule 1: %+v", r1)
				}
			},
		},
		{
			name: "toml rules",
			file: "c.toml",
			body: "[[webhook.endpoints]]\nname = \"t\"\n[[routing.rules]]\nsource = \"webhook\"\nkind = \"k\"\n[routing.rules.headers]\n\"X-A\" = \"1\"\n",
			check: func(t *testing.T, c Config) {
				if len(c.Routing.Rules) != 1 || c.Routing.Rules[0].Kind != "k" || c.Routing.Rules[0].Headers["x-a"] != "1" {
					t.Fatalf("rules: %+v", c.Routing.Rules)
				}
			},
		},
		{name: "rule missing source", file: "c.yaml", body: "webhook:\n  endpoints:\n    - name: a\nrouting:\n  rules:\n    - name: r1\n      kind: k\n", wantErr: "routing rule r1: source is required"},
		{name: "rule missing kind", file: "c.yaml", body: "webhook:\n  endpoints:\n    - name: a\nrouting:\n  rules:\n    - source: webhook\n", wantErr: "routing rule #0: kind is required"},
		{name: "rule negative max_attempts", file: "c.yaml", body: "webhook:\n  endpoints:\n    - name: a\nrouting:\n  rules:\n    - source: webhook\n      kind: k\n      max_attempts: -1\n", wantErr: "max_attempts"},
		{
			name: "targets",
			file: "c.yaml",
			body: "webhook:\n  endpoints:\n    - name: a\n" +
				"targets:\n  - name: sink\n    url: https://sink.example.com/x\n    method: put\n    timeout: 5s\n    max_response_bytes: 10\n    headers:\n      X-Token: t\n" +
				"  - name: lab\n    url: http://192.168.1.20:8080/hook\n    allow_private_networks: true\n" +
				"routing:\n  rules:\n    - source: webhook\n      kind: forward.sink\n",
			check: func(t *testing.T, c Config) {
				if len(c.Targets) != 2 {
					t.Fatalf("targets: %+v", c.Targets)
				}
				s := c.Targets[0].Target()
				if s.Name != "sink" || s.Method != "put" || s.Timeout != 5*time.Second || s.MaxResponseBytes != 10 ||
					s.Headers["x-token"] != "t" || s.AllowPrivateNetworks {
					t.Fatalf("sink: %+v", s)
				}
				if !c.Targets[1].AllowPrivateNetworks {
					t.Fatalf("lab: %+v", c.Targets[1])
				}
			},
		},
		{name: "target relative url", file: "c.yaml", body: "webhook:\n  endpoints:\n    - name: a\ntargets:\n  - name: x\n    url: /hook\n", wantErr: "absolute http or https"},
		{name: "target ftp url", file: "c.yaml", body: "webhook:\n  endpoints:\n    - name: a\ntargets:\n  - name: x\n    url: ftp://h/x\n", wantErr: "absolute http or https"},
		{name: "target private ip without opt-in", file: "c.yaml", body: "webhook:\n  endpoints:\n    - name: a\ntargets:\n  - name: x\n    url: http://10.0.0.1/x\n", wantErr: "allow_private_networks"},
		{name: "target hop-by-hop header", file: "c.yaml", body: "webhook:\n  endpoints:\n    - name: a\ntargets:\n  - name: x\n    url: https://h.example/x\n    headers:\n      Connection: close\n", wantErr: "hop-by-hop"},
		{name: "target duplicate name", file: "c.yaml", body: "webhook:\n  endpoints:\n    - name: a\ntargets:\n  - name: x\n    url: https://h.example/x\n  - name: x\n    url: https://h.example/y\n", wantErr: "duplicate target"},
		{name: "target timeout above lease", file: "c.yaml", body: "webhook:\n  endpoints:\n    - name: a\ntargets:\n  - name: x\n    url: https://h.example/x\n    timeout: 10m\n", wantErr: "below the job lease"},
		{name: "rule forwards to unknown target", file: "c.yaml", body: "webhook:\n  endpoints:\n    - name: a\nrouting:\n  rules:\n    - source: webhook\n      kind: forward.nope\n", wantErr: "no configured target"},
		{name: "negative max_body_bytes", file: "c.yaml", body: "webhook:\n  max_body_bytes: -1\n  endpoints:\n    - name: a\n", wantErr: "max_body_bytes"},
		{name: "negative signature_tolerance", file: "c.yaml", body: "webhook:\n  signature_tolerance: -1s\n  endpoints:\n    - name: a\n", wantErr: "signature_tolerance"},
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
	if len(c.Routing.Rules) != 2 {
		t.Fatalf("rules: %+v", c.Routing.Rules)
	}
	if len(c.Targets) != 1 || c.Targets[0].Name != "ci-hook" || c.Targets[0].AllowPrivateNetworks {
		t.Fatalf("targets: %+v", c.Targets)
	}
}
