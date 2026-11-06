package forward_test

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/forward"
)

var nopLog = zerolog.Nop()

// captured is one request seen by a test target.
type captured struct {
	Method string
	Header http.Header
	Body   []byte
}

// recorder is an httptest target that records requests and replies with
// the configured handler (default 204).
type recorder struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []captured
	hits atomic.Int32
}

func newRecorder(t *testing.T, reply http.HandlerFunc) *recorder {
	t.Helper()
	r := &recorder{}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.hits.Add(1)
		b, _ := io.ReadAll(req.Body)
		r.mu.Lock()
		r.reqs = append(r.reqs, captured{Method: req.Method, Header: req.Header.Clone(), Body: b})
		r.mu.Unlock()
		if reply != nil {
			reply(w, req)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *recorder) last(t *testing.T) captured {
	t.Helper()
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.reqs) == 0 {
		t.Fatal("target received no request")
	}
	return r.reqs[len(r.reqs)-1]
}

// localTarget points at an httptest server, which listens on loopback, so
// it needs the private-network opt-in.
func localTarget(name, url string) forward.Target {
	return forward.Target{Name: name, URL: url, AllowPrivateNetworks: true}
}

func mustNew(t *testing.T, tg forward.Target) *forward.Forwarder {
	t.Helper()
	f, err := forward.New(tg, nopLog)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestDoClassifiesStatus(t *testing.T) {
	tests := []struct {
		status  int
		wantErr error // nil = success
	}{
		{http.StatusOK, nil},
		{http.StatusAccepted, nil},
		{http.StatusNoContent, nil},
		{http.StatusMovedPermanently, forward.ErrRedirectRefused},
		{http.StatusFound, forward.ErrRedirectRefused},
		{http.StatusTemporaryRedirect, forward.ErrRedirectRefused},
		{http.StatusPermanentRedirect, forward.ErrRedirectRefused},
		{http.StatusBadRequest, forward.ErrUnexpectedStatus},
		{http.StatusTooManyRequests, forward.ErrUnexpectedStatus},
		{http.StatusInternalServerError, forward.ErrUnexpectedStatus},
		{http.StatusServiceUnavailable, forward.ErrUnexpectedStatus},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			srv := newRecorder(t, func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tt.status)
				_, _ = io.WriteString(w, "out")
			})
			res, err := mustNew(t, localTarget("s", srv.URL)).Do(context.Background(), []byte("x"))
			if tt.wantErr == nil && err != nil {
				t.Fatalf("err = %v, want success", err)
			}
			if tt.wantErr != nil && !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
			wantBody := "out"
			if tt.status == http.StatusNoContent {
				wantBody = "" // 204 carries no body
			}
			if res.StatusCode != tt.status || string(res.Body) != wantBody || res.Duration <= 0 {
				t.Fatalf("result = %+v", res)
			}
		})
	}
}

// Acceptance (Parker, PK-34): a 3xx is refused, not followed, and counts
// as a failed attempt.
func TestRedirectIsNotFollowed(t *testing.T) {
	elsewhere := newRecorder(t, nil)
	for _, code := range []int{301, 302, 303, 307, 308} {
		srv := newRecorder(t, func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, elsewhere.URL+"/stolen", code)
		})
		res, err := mustNew(t, localTarget("r", srv.URL)).Do(context.Background(), []byte("secret body"))
		if !errors.Is(err, forward.ErrRedirectRefused) || res.StatusCode != code {
			t.Fatalf("%d: err = %v, res = %+v", code, err, res)
		}
	}
	if n := elsewhere.hits.Load(); n != 0 {
		t.Fatalf("redirect target was hit %d times", n)
	}
}

// Acceptance: only the original body bytes and configured headers are sent.
func TestDoSendsBodyAndConfiguredHeadersOnly(t *testing.T) {
	srv := newRecorder(t, nil)
	body := []byte{'{', 0x00, 0xff, '\n', '}'} // arbitrary bytes, unchanged
	tg := localTarget("h", srv.URL+"/hook?q=1")
	tg.Method = "PUT"
	tg.Headers = map[string]string{"X-Postkeep-Token": "abc", "content-type": "application/json"}
	if _, err := mustNew(t, tg).Do(context.Background(), body); err != nil {
		t.Fatal(err)
	}
	got := srv.last(t)
	if got.Method != http.MethodPut || !bytes.Equal(got.Body, body) {
		t.Fatalf("method %s body %q", got.Method, got.Body)
	}
	if got.Header.Get("X-Postkeep-Token") != "abc" || got.Header.Get("Content-Type") != "application/json" ||
		got.Header.Get("User-Agent") != forward.UserAgent {
		t.Fatalf("headers = %v", got.Header)
	}
	allowed := map[string]bool{
		"X-Postkeep-Token": true, "Content-Type": true, "User-Agent": true,
		"Content-Length": true, "Accept-Encoding": true,
	}
	for k := range got.Header {
		if !allowed[k] {
			t.Errorf("unexpected header %s: %q", k, got.Header.Get(k))
		}
	}
}

func TestDoTruncatesResponse(t *testing.T) {
	srv := newRecorder(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, strings.Repeat("a", 1000))
	})
	tg := localTarget("big", srv.URL)
	tg.MaxResponseBytes = 100
	res, err := mustNew(t, tg).Do(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Body) != 100 || !res.Truncated {
		t.Fatalf("len %d truncated %v", len(res.Body), res.Truncated)
	}

	tg.MaxResponseBytes = 1000
	res, err = mustNew(t, tg).Do(context.Background(), nil)
	if err != nil || len(res.Body) != 1000 || res.Truncated {
		t.Fatalf("exact fit: err %v len %d truncated %v", err, len(res.Body), res.Truncated)
	}
}

func TestDoTimeoutAndCancel(t *testing.T) {
	release := make(chan struct{})
	srv := newRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	defer close(release)

	tg := localTarget("slow", srv.URL)
	tg.Timeout = 50 * time.Millisecond
	_, err := mustNew(t, tg).Do(context.Background(), nil)
	var ne net.Error
	if !errors.As(err, &ne) || !ne.Timeout() {
		t.Fatalf("timeout: err = %v", err)
	}

	tg.Timeout = time.Minute
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = mustNew(t, tg).Do(ctx, nil)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("ctx: err = %v", err)
	}
}

func TestDoNetworkErrorHidesURL(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close() // nothing listens now
	_, err = mustNew(t, localTarget("down", "http://"+addr+"/x?token=s3cret")).Do(context.Background(), nil)
	if err == nil || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("err = %v", err)
	}
	if errors.Is(err, forward.ErrBlockedAddress) {
		t.Fatalf("opt-in target reported blocked: %v", err)
	}
}
