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
	t.Setenv("POSTKEEP_AUTH_USERNAME", "admin")
	t.Setenv("POSTKEEP_AUTH_PASSWORD", "test-secret-ok")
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
		{name: "replay max_events default", file: "c.yaml", body: "webhook:\n  endpoints:\n    - name: a\n", check: func(t *testing.T, c Config) {
			if c.Replay.MaxEvents != 10000 {
				t.Fatalf("replay.max_events = %d, want 10000", c.Replay.MaxEvents)
			}
		}},
		{name: "replay max_events from file", file: "c.yaml", body: "replay:\n  max_events: 500\nwebhook:\n  endpoints:\n    - name: a\n", check: func(t *testing.T, c Config) {
			if c.Replay.MaxEvents != 500 {
				t.Fatalf("replay.max_events = %d, want 500", c.Replay.MaxEvents)
			}
		}},
		{name: "replay max_events from env", file: "c.yaml", body: "webhook:\n  endpoints:\n    - name: a\n", env: map[string]string{"POSTKEEP_REPLAY_MAX_EVENTS": "25"}, check: func(t *testing.T, c Config) {
			if c.Replay.MaxEvents != 25 {
				t.Fatalf("replay.max_events = %d, want 25", c.Replay.MaxEvents)
			}
		}},
		{name: "replay max_events zero", file: "c.yaml", body: "replay:\n  max_events: 0\nwebhook:\n  endpoints:\n    - name: a\n", wantErr: "replay.max_events"},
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

func TestExampleConfigRejectsPlaceholders(t *testing.T) {
	_, err := loadConfig("../../postkeepd.example.yaml")
	if err == nil || !errors.Is(err, errPlaceholderSecret) {
		t.Fatalf("err = %v, want errPlaceholderSecret", err)
	}
	if !strings.Contains(err.Error(), "auth.password") {
		t.Fatalf("err = %v, want auth.password in the message", err)
	}
	if strings.Contains(strings.ToLower(err.Error()), "change-me") {
		t.Fatalf("error leaked the secret value: %v", err)
	}
}

func TestExampleConfigLoadsWhenSecretsReplaced(t *testing.T) {
	raw, err := os.ReadFile("../../postkeepd.example.yaml")
	if err != nil {
		t.Fatal(err)
	}
	body := strings.ReplaceAll(string(raw), "change-me", "test-secret-ok")
	c, err := loadConfig(writeConfig(t, "example.yaml", body))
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

func TestRejectsPlaceholderSecrets(t *testing.T) {
	base := "listen: :8080\ndb: x.db\nwebhook:\n  endpoints:\n    - name: a\n      secret: real-webhook-secret\n"
	authOK := "auth:\n  username: admin\n  password: real-auth-secret\n"
	tests := []struct {
		name    string
		body    string
		env     map[string]string
		wantKey string
		wantOK  bool
	}{
		{
			name:   "valid secrets",
			body:   authOK + base,
			wantOK: true,
		},
		{
			name:    "auth.password change-me",
			body:    "auth:\n  username: admin\n  password: change-me\n" + base,
			wantKey: "auth.password",
		},
		{
			name:    "auth.password Change-Me case",
			body:    "auth:\n  username: admin\n  password: Change-Me\n" + base,
			wantKey: "auth.password",
		},
		{
			name:    "auth.password changeme",
			body:    "auth:\n  username: admin\n  password: changeme\n" + base,
			wantKey: "auth.password",
		},
		{
			name:    "auth.password replace-me",
			body:    "auth:\n  username: admin\n  password: replace-me\n" + base,
			wantKey: "auth.password",
		},
		{
			name:    "auth.password whitespace-only",
			body:    "auth:\n  username: admin\n  password: \"   \"\n" + base,
			wantKey: "auth is not configured",
		},
		{
			name:    "auth.password via env placeholder",
			body:    "auth:\n  username: admin\n" + base,
			env:     map[string]string{"POSTKEEP_AUTH_PASSWORD": "change-me"},
			wantKey: "auth.password",
		},
		{
			name:    "webhook secret change-me",
			body:    authOK + "listen: :8080\ndb: x.db\nwebhook:\n  endpoints:\n    - name: github\n      secret: change-me\n",
			wantKey: "webhook.endpoints[github].secret",
		},
		{
			name:    "webhook secret replace-me with spaces",
			body:    authOK + "listen: :8080\ndb: x.db\nwebhook:\n  endpoints:\n    - name: github\n      secret: \"  replace-me  \"\n",
			wantKey: "webhook.endpoints[github].secret",
		},
		{
			name:   "empty webhook secret allowed",
			body:   authOK + "listen: :8080\ndb: x.db\nwebhook:\n  endpoints:\n    - name: open\n",
			wantOK: true,
		},
		{
			name:   "disabled auth may keep a placeholder password",
			body:   "auth:\n  disabled: true\n  username: admin\n  password: change-me\nlisten: :8080\ndb: x.db\nwebhook:\n  endpoints:\n    - name: open\n",
			wantOK: true,
		},
		{
			name:    "target Authorization Bearer change-me",
			body:    authOK + base + "targets:\n  - name: ci-hook\n    url: https://ci.example.com/hooks/postkeep\n    headers:\n      Authorization: \"Bearer change-me\"\n",
			wantKey: "targets[ci-hook].headers.",
		},
		{
			name:   "target Authorization real bearer token",
			body:   authOK + base + "targets:\n  - name: ci-hook\n    url: https://ci.example.com/hooks/postkeep\n    headers:\n      Authorization: \"Bearer real-token-ok\"\n",
			wantOK: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			c, err := loadConfig(writeConfig(t, "c.yaml", tt.body))
			if tt.wantOK {
				if err != nil {
					t.Fatalf("err = %v", err)
				}
				if c.Listen == "" {
					t.Fatal("empty config")
				}
				return
			}
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), tt.wantKey) {
				t.Fatalf("err = %v, want key %q", err, tt.wantKey)
			}
			if tt.wantKey != "auth is not configured" && !errors.Is(err, errPlaceholderSecret) {
				t.Fatalf("err = %v, want errPlaceholderSecret", err)
			}
			low := strings.ToLower(err.Error())
			for _, leaked := range []string{"change-me", "changeme", "replace-me", "replaceme"} {
				if strings.Contains(low, leaked) {
					t.Fatalf("error leaked the secret value %q: %v", leaked, err)
				}
			}
		})
	}
}

func TestRejectsPlaceholderTargetHeadersReportsSortedKey(t *testing.T) {
	body := "auth:\n  username: admin\n  password: real-auth-secret\n" +
		"listen: :8080\ndb: x.db\nwebhook:\n  endpoints:\n    - name: a\n      secret: real-webhook-secret\n" +
		"targets:\n  - name: ci-hook\n    url: https://ci.example.com/hooks/postkeep\n    headers:\n      zzz: change-me\n      aaa: change-me\n"
	_, err := loadConfig(writeConfig(t, "c.yaml", body))
	if err == nil {
		t.Fatal("expected error")
	}
	want := "targets[ci-hook].headers.aaa"
	if !strings.Contains(err.Error(), want) {
		t.Fatalf("err = %v, want key %q", err, want)
	}
	if strings.Contains(err.Error(), "headers.zzz") {
		t.Fatalf("err named a later key: %v", err)
	}
	if !errors.Is(err, errPlaceholderSecret) {
		t.Fatalf("err = %v, want errPlaceholderSecret", err)
	}
	if strings.Contains(strings.ToLower(err.Error()), "change-me") {
		t.Fatalf("error leaked the secret value: %v", err)
	}
}
