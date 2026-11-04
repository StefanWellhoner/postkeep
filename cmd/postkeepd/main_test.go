package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source/webhook"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

// startServer runs postkeepd in-process and returns its base URL, the DB
// path, and a stop func that cancels and returns run's error.
func startServer(t *testing.T, endpoints string) (string, string, func() error) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "pk.db")
	cfg := writeConfig(t, "postkeepd.yaml", fmt.Sprintf(
		"listen: 127.0.0.1:0\ndb: %q\nlog_level: debug\nwebhook:\n  endpoints:\n%s", dbPath, endpoints))
	ctx, cancel := context.WithCancel(context.Background())
	addrc := make(chan string, 1)
	errc := make(chan error, 1)
	logs := &syncBuf{}
	go func() { errc <- run(ctx, []string{"-config", cfg}, logs, func(a string) { addrc <- a }) }()
	var addr string
	select {
	case addr = <-addrc:
	case err := <-errc:
		cancel()
		t.Fatalf("run: %v\n%s", err, logs)
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("server did not start")
	}
	var once sync.Once
	var runErr error
	stop := func() error {
		once.Do(func() { cancel(); runErr = <-errc })
		return runErr
	}
	t.Cleanup(func() { _ = stop() })
	return "http://" + addr, dbPath, stop
}

func TestPostkeepdAcceptsAndStoresWebhooks(t *testing.T) {
	base, dbPath, stop := startServer(t,
		"    - name: gh\n      secret: s3cret\n      dedupe_header: X-Delivery\n    - name: open\n")

	tests := []struct {
		name     string
		path     string
		body     string
		sig      string // "" = none, "good" = valid
		wantCode int
	}{
		{"signed ok", "/in/gh", `{"a":1}`, "good", http.StatusAccepted},
		{"bad signature", "/in/gh", `{"a":2}`, "deadbeef", http.StatusUnauthorized},
		{"missing signature", "/in/gh", `{"a":3}`, "", http.StatusUnauthorized},
		{"open endpoint", "/in/open", `hello`, "", http.StatusAccepted},
		{"unknown endpoint", "/in/nope", `x`, "", http.StatusNotFound},
		{"healthz", "/healthz", "", "", http.StatusOK},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			method := http.MethodPost
			if tt.path == "/healthz" {
				method = http.MethodGet
			}
			req, _ := http.NewRequest(method, base+tt.path, strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("X-Delivery", "d-"+tt.name)
			switch tt.sig {
			case "":
			case "good":
				req.Header.Set(webhook.SignatureHeader, sign("s3cret", []byte(tt.body)))
			default:
				req.Header.Set(webhook.SignatureHeader, tt.sig)
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			b, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if resp.StatusCode != tt.wantCode {
				t.Fatalf("status = %d, want %d: %s", resp.StatusCode, tt.wantCode, b)
			}
		})
	}

	if err := stop(); err != nil {
		t.Fatalf("graceful stop: %v", err)
	}

	// Reopen the DB after shutdown: exactly the two accepted events persist.
	db, err := sqlite.OpenDB(context.Background(), dbPath, sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	evs, err := db.ListEvents(context.Background(), store.ListEventsOpts{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 2 {
		t.Fatalf("stored %d events, want 2: %+v", len(evs), evs)
	}
	byEP := map[string]store.Event{}
	for _, e := range evs {
		byEP[e.Endpoint] = e
	}
	gh, ok := byEP["gh"]
	if !ok || string(gh.Body) != `{"a":1}` || gh.DedupeKey != "d-signed ok" || gh.Source != webhook.DefaultName {
		t.Fatalf("gh event: %+v", gh)
	}
	if gh.Headers[webhook.MethodKey] != http.MethodPost || gh.Headers[webhook.PathKey] != "/in/gh" {
		t.Fatalf("gh headers: %+v", gh.Headers)
	}
	if op, ok := byEP["open"]; !ok || string(op.Body) != "hello" || op.DedupeKey != "" {
		t.Fatalf("open event: %+v", op)
	}
}

func TestRunRefusesBadConfig(t *testing.T) {
	tests := []struct {
		name    string
		body    string
		wantErr string
	}{
		{"zero endpoints", "listen: 127.0.0.1:0\n", "no webhook endpoints"},
		{"bad log level", "log_level: loud\nwebhook:\n  endpoints:\n    - name: a\n", "log_level"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := writeConfig(t, "c.yaml", tt.body+fmt.Sprintf("db: %q\n", filepath.Join(t.TempDir(), "x.db")))
			err := run(context.Background(), []string{"-config", p}, io.Discard, func(string) { t.Error("started") })
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want %q", err, tt.wantErr)
			}
		})
	}
}

func TestRunListenError(t *testing.T) {
	base, _, _ := startServer(t, "    - name: a\n")
	addr := strings.TrimPrefix(base, "http://")
	p := writeConfig(t, "c.yaml", fmt.Sprintf("listen: %q\ndb: %q\nwebhook:\n  endpoints:\n    - name: a\n",
		addr, filepath.Join(t.TempDir(), "y.db")))
	err := run(context.Background(), []string{"-config", p}, io.Discard, nil)
	if err == nil || !strings.Contains(err.Error(), "listen") {
		t.Fatalf("err = %v", err)
	}
}
