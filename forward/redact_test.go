package forward_test

import (
	"bytes"
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/forward"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

const (
	pathSecret  = "PathSecret7f3a9"
	querySecret = "QuerySecret0b1c2"
)

// lockedBuf is a goroutine-safe log sink.
type lockedBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}
func (l *lockedBuf) String() string { l.mu.Lock(); defer l.mu.Unlock(); return l.b.String() }

func assertNoSecrets(t *testing.T, where, s string) {
	t.Helper()
	for _, secret := range []string{pathSecret, querySecret} {
		if strings.Contains(s, secret) {
			t.Errorf("%s leaks %q: %s", where, secret, s)
		}
	}
}

// secretURL returns base + a path and query that both carry secrets.
func secretURL(base string) string {
	return base + "/hooks/" + pathSecret + "?token=" + querySecret
}

// failingTargets returns, per failure mode, a target URL with secrets in
// its path and query and the timeout to use.
func failingTargets(t *testing.T) map[string]struct {
	url     string
	timeout time.Duration
} {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	refused := "http://" + ln.Addr().String()
	_ = ln.Close() // nothing listens: connection refused

	release := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	t.Cleanup(func() { close(release); slow.Close() })

	return map[string]struct {
		url     string
		timeout time.Duration
	}{
		"connection refused": {secretURL(refused), 2 * time.Second},
		"timeout":            {secretURL(slow.URL), 50 * time.Millisecond},
	}
}

// Parker review 1, P1: a real debug logger on connection failure and on
// timeout; neither the logs nor the returned error carry the URL's path or
// query secrets.
func TestForwardErrorsAndDebugLogsRedactURL(t *testing.T) {
	for name, tc := range failingTargets(t) {
		t.Run(name, func(t *testing.T) {
			logs := &lockedBuf{}
			log := zerolog.New(logs).Level(zerolog.DebugLevel)
			tg := localTarget("leaky", tc.url)
			tg.Timeout = tc.timeout
			f, err := forward.New(tg, log)
			if err != nil {
				t.Fatal(err)
			}
			_, err = f.Do(context.Background(), []byte("x"))
			if err == nil {
				t.Fatal("want an error")
			}
			if !strings.Contains(logs.String(), "forward failed") {
				t.Fatalf("debug log not written: %q", logs.String())
			}
			assertNoSecrets(t, "returned error", err.Error())
			assertNoSecrets(t, "debug log", logs.String())
			if name == "timeout" {
				var ne net.Error
				if !errors.As(err, &ne) || !ne.Timeout() {
					t.Fatalf("redaction lost the timeout cause: %v", err)
				}
			}
		})
	}
}

// Parker review 1, P1: the stored job error (shown in the UI) and the job
// engine's own logs are secret-free too.
func TestJobErrorsRedactURL(t *testing.T) {
	for name, tc := range failingTargets(t) {
		t.Run(name, func(t *testing.T) {
			logs := &lockedBuf{}
			log := zerolog.New(logs).Level(zerolog.DebugLevel)
			db, err := sqlite.OpenDB(context.Background(), filepath.Join(t.TempDir(), "pk.db"), sqlite.Options{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = db.Close() }()
			c, err := postkeep.New(db, postkeep.Options{Logger: log, PollInterval: 10 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			tg := localTarget("leaky", tc.url)
			tg.Timeout = tc.timeout
			f, err := forward.New(tg, log)
			if err != nil {
				t.Fatal(err)
			}
			if err := forward.Register(c, f, nil); err != nil {
				t.Fatal(err)
			}
			startClient(t, c)
			j := ingest(t, c, f, store.NewEvent{Source: "webhook", Body: []byte("x")}, 1)
			j = waitJob(t, db, j.ID, store.JobStateFailed)
			if j.LastError == "" {
				t.Fatal("empty job error")
			}
			assertNoSecrets(t, "job error", j.LastError)
			atts, err := db.ListAttempts(context.Background(), j.ID, 0)
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range atts {
				assertNoSecrets(t, "attempt error", a.Error)
			}
			_ = c.Stop(context.Background())
			assertNoSecrets(t, "logs", logs.String())
		})
	}
}

// Parker review 1, P1: a malformed configured URL is rejected without
// echoing it (url.Parse errors repeat the input).
func TestValidateMalformedURLRedacted(t *testing.T) {
	for _, raw := range []string{
		"https://hooks.example.com:" + pathSecret + "/x?token=" + querySecret,  // bad port
		"https://hooks.example.com/" + pathSecret + "%zz?token=" + querySecret, // bad escape
		"https://hooks example.com/" + pathSecret + "?token=" + querySecret,    // bad host
		"http://[::1/" + pathSecret + "?token=" + querySecret,                  // bad IPv6 literal
	} {
		err := forward.Target{Name: "bad", URL: raw}.Validate()
		if !errors.Is(err, forward.ErrInvalidTarget) || !strings.Contains(err.Error(), "malformed") {
			t.Fatalf("%q: err = %v", raw, err)
		}
		assertNoSecrets(t, "validation error", err.Error())
		if _, err := forward.New(forward.Target{Name: "bad", URL: raw}, zerolog.Nop()); err == nil {
			t.Fatalf("%q: New accepted it", raw)
		} else {
			assertNoSecrets(t, "New error", err.Error())
		}
	}
}
