package forward_test

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/forward"
)

// Parker review 1 (nit): delivery semantics when the response body breaks.
// A 2xx status confirms delivery; a failed body read only loses output.

// rawStatus replies with status, a Content-Length longer than the body it
// writes, then closes the connection: a premature EOF after headers.
func rawStatus(status int, partial string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		conn, buf, err := w.(http.Hijacker).Hijack()
		if err != nil {
			panic(err)
		}
		defer func() { _ = conn.Close() }()
		_, _ = fmt.Fprintf(buf, "HTTP/1.1 %d %s\r\nContent-Length: 1000\r\n\r\n%s", status, http.StatusText(status), partial)
		_ = buf.Flush()
	}
}

func TestPrematureEOFAfterHeaders(t *testing.T) {
	ok := newRecorder(t, rawStatus(http.StatusOK, "partial"))
	res, err := mustNew(t, localTarget("eof", ok.URL)).Do(context.Background(), nil)
	if err != nil || res.StatusCode != 200 || string(res.Body) != "partial" {
		t.Fatalf("2xx + EOF: err %v res %+v", err, res)
	}

	bad := newRecorder(t, rawStatus(http.StatusBadGateway, "partial"))
	res, err = mustNew(t, localTarget("eof5", bad.URL)).Do(context.Background(), nil)
	if !errors.Is(err, forward.ErrUnexpectedStatus) || res.StatusCode != 502 {
		t.Fatalf("5xx + EOF: err %v res %+v", err, res)
	}
}

// stallAfterHeaders sends a 200 and some body, then stalls until the client
// gives up.
func stallAfterHeaders(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("head"))
	w.(http.Flusher).Flush()
	<-r.Context().Done()
}

func TestTimeoutAfterHeadersIsDelivered(t *testing.T) {
	srv := newRecorder(t, stallAfterHeaders)
	tg := localTarget("stall", srv.URL)
	tg.Timeout = 100 * time.Millisecond
	start := time.Now()
	res, err := mustNew(t, tg).Do(context.Background(), nil)
	if err != nil || res.StatusCode != 200 || string(res.Body) != "head" {
		t.Fatalf("err %v res %+v", err, res)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("not bounded by timeout: %s", took)
	}
}

func TestCancelAfterHeadersIsDelivered(t *testing.T) {
	srv := newRecorder(t, stallAfterHeaders)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	res, err := mustNew(t, localTarget("cancel", srv.URL)).Do(ctx, nil)
	if err != nil || res.StatusCode != 200 || string(res.Body) != "head" {
		t.Fatalf("err %v res %+v", err, res)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Fatalf("not bounded by ctx: %s", took)
	}
}

// A slow, endless response stops being read at the capture limit, long
// before the timeout.
func TestSlowResponseStopsAtCaptureLimit(t *testing.T) {
	srv := newRecorder(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		bw := bufio.NewWriter(w)
		for {
			_, _ = bw.WriteString(strings.Repeat("s", 10))
			_ = bw.Flush()
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	})
	tg := localTarget("slow", srv.URL)
	tg.MaxResponseBytes = 50
	tg.Timeout = 30 * time.Second
	start := time.Now()
	res, err := mustNew(t, tg).Do(context.Background(), nil)
	if err != nil || len(res.Body) != 50 || !res.Truncated {
		t.Fatalf("err %v len %d truncated %v", err, len(res.Body), res.Truncated)
	}
	if took := time.Since(start); took > 5*time.Second {
		t.Fatalf("read past the capture limit: %s", took)
	}
}
