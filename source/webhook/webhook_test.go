package webhook_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source/webhook"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

type env struct {
	db      *sqlite.DB
	srv     *httptest.Server
	handler http.Handler
}

func setup(t *testing.T, storeMax int64, cfg webhook.Config) env {
	t.Helper()
	return setupStore(t, sqlite.Options{MaxBodyBytes: storeMax}, cfg)
}

func setupStore(t *testing.T, opts sqlite.Options, cfg webhook.Config) env {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.OpenDB(ctx, filepath.Join(t.TempDir(), "pk.db"), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	c, err := postkeep.New(db, postkeep.Options{DisableRetention: true})
	if err != nil {
		t.Fatal(err)
	}
	src, err := webhook.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(src.Handler(c))
	t.Cleanup(srv.Close)
	return env{db: db, srv: srv, handler: src.Handler(c)}
}

func signAt(secret string, ts time.Time, body []byte) string {
	t := strconv.FormatInt(ts.Unix(), 10)
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(t))
	m.Write([]byte("."))
	m.Write(body)
	return "t=" + t + ",v1=" + hex.EncodeToString(m.Sum(nil))
}

func sign(secret string, body []byte) string {
	return signAt(secret, time.Now(), body)
}

func post(t *testing.T, url string, body []byte, hdr map[string]string) *http.Response {
	t.Helper()
	req, _ := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

func eventID(t *testing.T, resp *http.Response) int64 {
	t.Helper()
	var out struct {
		EventID int64 `json:"event_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.EventID == 0 {
		t.Fatalf("decode event_id: %v %+v", err, out)
	}
	return out.EventID
}

func countEvents(t *testing.T, db *sqlite.DB) int {
	t.Helper()
	evs, err := db.ListEvents(context.Background(), store.ListEventsOpts{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	return len(evs)
}

var cfg = webhook.Config{Endpoints: []webhook.Endpoint{
	{Name: "signed", Secret: "s3cret", DedupeHeader: "Delivery-Id"},
	{Name: "open"},
}}

func TestSignedHappyPath(t *testing.T) {
	e := setup(t, 0, cfg)
	body := []byte(`{"order":1}`)
	resp := post(t, e.srv.URL+"/in/signed", body, map[string]string{
		webhook.SignatureHeader: sign("s3cret", body),
		"Content-Type":          "application/json",
		"Delivery-Id":           "d-42",
		"X-Extra":               "yes",
	})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	ev, err := e.db.GetEvent(context.Background(), eventID(t, resp))
	if err != nil {
		t.Fatal(err)
	}
	if ev.Source != "webhook" || ev.Endpoint != "signed" || !bytes.Equal(ev.Body, body) ||
		ev.ContentType != "application/json" || ev.DedupeKey != "d-42" {
		t.Fatalf("event = %+v", ev)
	}
	if ev.Headers[webhook.MethodKey] != "POST" || ev.Headers[webhook.PathKey] != "/in/signed" || ev.Headers["X-Extra"] != "yes" {
		t.Fatalf("headers = %v", ev.Headers)
	}
}

func TestBadSignatureRejected(t *testing.T) {
	e := setup(t, 0, cfg)
	body := []byte(`x`)
	for name, sig := range map[string]string{"missing": "", "wrong": sign("other", body), "nothex": "zz"} {
		t.Run(name, func(t *testing.T) {
			h := map[string]string{}
			if sig != "" {
				h[webhook.SignatureHeader] = sig
			}
			if resp := post(t, e.srv.URL+"/in/signed", body, h); resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status = %d", resp.StatusCode)
			}
		})
	}
	if n := countEvents(t, e.db); n != 0 {
		t.Fatalf("stored %d events", n)
	}
}

func TestSignatureReplayWindow(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	body := []byte(`{"order":1}`)
	cfg := webhook.Config{
		Endpoints:          []webhook.Endpoint{{Name: "signed", Secret: "s3cret"}},
		Now:                func() time.Time { return now },
		SignatureTolerance: 5 * time.Minute,
	}
	e := setup(t, 0, cfg)
	good := headerMAC("s3cret", strconv.FormatInt(now.Unix(), 10), body)
	wrong := headerMAC("other", strconv.FormatInt(now.Unix(), 10), body)
	tamperedBody := headerMAC("s3cret", strconv.FormatInt(now.Unix(), 10), []byte(`{"order":2}`))
	oldT := now.Add(-10 * time.Minute).Unix()
	futureT := now.Add(10 * time.Minute).Unix()
	boundPast := now.Add(-5 * time.Minute).Unix()
	boundFuture := now.Add(5 * time.Minute).Unix()
	justOverPast := now.Add(-5*time.Minute - time.Second).Unix()
	justOverFuture := now.Add(5*time.Minute + time.Second).Unix()
	tests := []struct {
		name   string
		header string
		body   []byte
		want   int
	}{
		{name: "valid", header: signAt("s3cret", now, body), body: body, want: http.StatusAccepted},
		{name: "wrong secret", header: signAt("other", now, body), body: body, want: http.StatusUnauthorized},
		{name: "tampered body", header: "t=" + strconv.FormatInt(now.Unix(), 10) + ",v1=" + tamperedBody, body: body, want: http.StatusUnauthorized},
		{name: "tampered timestamp", header: "t=" + strconv.FormatInt(now.Add(-time.Minute).Unix(), 10) + ",v1=" + good, body: body, want: http.StatusUnauthorized},
		{name: "missing header", header: "", body: body, want: http.StatusUnauthorized},
		{name: "malformed", header: "not-a-signature", body: body, want: http.StatusUnauthorized},
		{name: "legacy body-only", header: good, body: body, want: http.StatusUnauthorized},
		{name: "missing t", header: "v1=" + good, body: body, want: http.StatusUnauthorized},
		{name: "missing v1", header: "t=" + strconv.FormatInt(now.Unix(), 10), body: body, want: http.StatusUnauthorized},
		{name: "too old", header: signAt("s3cret", time.Unix(oldT, 0), body), body: body, want: http.StatusUnauthorized},
		{name: "too far in future", header: signAt("s3cret", time.Unix(futureT, 0), body), body: body, want: http.StatusUnauthorized},
		{name: "boundary past", header: signAt("s3cret", time.Unix(boundPast, 0), body), body: body, want: http.StatusAccepted},
		{name: "boundary future", header: signAt("s3cret", time.Unix(boundFuture, 0), body), body: body, want: http.StatusAccepted},
		{name: "just over past", header: signAt("s3cret", time.Unix(justOverPast, 0), body), body: body, want: http.StatusUnauthorized},
		{name: "just over future", header: signAt("s3cret", time.Unix(justOverFuture, 0), body), body: body, want: http.StatusUnauthorized},
		{name: "multiple v1 one matches", header: "t=" + strconv.FormatInt(now.Unix(), 10) + ",v1=" + wrong + ",v1=" + good, body: body, want: http.StatusAccepted},
		{name: "multiple v1 none match", header: "t=" + strconv.FormatInt(now.Unix(), 10) + ",v1=" + wrong + ",v1=" + tamperedBody, body: body, want: http.StatusUnauthorized},
		{name: "unknown key ignored", header: "t=" + strconv.FormatInt(now.Unix(), 10) + ",v1=" + good + ",v0=deadbeef", body: body, want: http.StatusAccepted},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := map[string]string{}
			if tt.header != "" {
				h[webhook.SignatureHeader] = tt.header
			}
			resp := post(t, e.srv.URL+"/in/signed", tt.body, h)
			if resp.StatusCode != tt.want {
				b, _ := io.ReadAll(resp.Body)
				t.Fatalf("status = %d, want %d: %s", resp.StatusCode, tt.want, b)
			}
		})
	}
}

func headerMAC(secret, tRaw string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(tRaw))
	m.Write([]byte("."))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

func TestSignatureRejectionLogged(t *testing.T) {
	var buf bytes.Buffer
	now := time.Unix(1_700_000_000, 0)
	body := []byte(`{"order":1}`)
	secret := "s3cret"
	cfg := webhook.Config{
		Endpoints:          []webhook.Endpoint{{Name: "signed", Secret: secret}},
		Now:                func() time.Time { return now },
		SignatureTolerance: 5 * time.Minute,
		Logger:             zerolog.New(&buf).Level(zerolog.DebugLevel),
	}
	e := setup(t, 0, cfg)
	good := headerMAC(secret, strconv.FormatInt(now.Unix(), 10), body)
	tests := []struct {
		name   string
		header string
		reason string
	}{
		{name: "malformed", header: "not-a-signature", reason: "malformed"},
		{name: "out of window", header: signAt(secret, now.Add(-10*time.Minute), body), reason: "out of window"},
		{name: "MAC mismatch", header: "t=" + strconv.FormatInt(now.Unix(), 10) + ",v1=" + good, reason: "MAC mismatch"},
	}
	// The MAC-mismatch case signs the same t against a different body
	// so the header is well-formed and in-window, but the MAC is wrong.
	tests[2].header = "t=" + strconv.FormatInt(now.Unix(), 10) + ",v1=" + headerMAC(secret, strconv.FormatInt(now.Unix(), 10), []byte(`{"order":2}`))

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buf.Reset()
			h := map[string]string{}
			if tt.header != "" {
				h[webhook.SignatureHeader] = tt.header
			}
			resp := post(t, e.srv.URL+"/in/signed", body, h)
			if resp.StatusCode != http.StatusUnauthorized {
				t.Fatalf("status = %d", resp.StatusCode)
			}
			gotBody, _ := io.ReadAll(resp.Body)
			if string(gotBody) != "invalid signature\n" {
				t.Fatalf("body = %q, want uniform 401", gotBody)
			}
			logs := buf.String()
			if !strings.Contains(logs, `"reason":"`+tt.reason+`"`) {
				t.Fatalf("log %q missing reason %q", logs, tt.reason)
			}
			if !strings.Contains(logs, `"endpoint":"signed"`) {
				t.Fatalf("log %q missing endpoint", logs)
			}
			if !strings.Contains(logs, "webhook signature rejected") {
				t.Fatalf("log %q missing message", logs)
			}
			for _, leak := range []string{secret, good, string(body), `{"order":2}`} {
				if leak != "" && strings.Contains(logs, leak) {
					t.Fatalf("log %q leaked %q", logs, leak)
				}
			}
		})
	}
}

// A redelivery with the same Delivery-Id gets the same 202 and the original
// event id, and no new event is stored (ADR-0007).
func TestRedeliverySameStatusAndEventID(t *testing.T) {
	e := setup(t, 0, cfg)
	first := []byte(`{"order":1}`)
	again := []byte(`{"order":1,"retry":true}`)
	var ids []int64
	for _, body := range [][]byte{first, again, again} {
		resp := post(t, e.srv.URL+"/in/signed", body, map[string]string{
			webhook.SignatureHeader: sign("s3cret", body),
			"Delivery-Id":           "d-dup",
		})
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("status = %d", resp.StatusCode)
		}
		ids = append(ids, eventID(t, resp))
	}
	if ids[0] != ids[1] || ids[1] != ids[2] {
		t.Fatalf("event ids = %v, want one id", ids)
	}
	if n := countEvents(t, e.db); n != 1 {
		t.Fatalf("events = %d, want 1", n)
	}
	ev, err := e.db.GetEvent(context.Background(), ids[0])
	if err != nil {
		t.Fatal(err)
	}
	if ev.DuplicateCount != 2 || !bytes.Equal(ev.Body, first) {
		t.Fatalf("event = count %d body %q, want count 2 and the first body", ev.DuplicateCount, ev.Body)
	}
}

func TestOpenEndpointNoDedupe(t *testing.T) {
	e := setup(t, 0, cfg)
	resp := post(t, e.srv.URL+"/in/open", []byte("hi"), map[string]string{"Delivery-Id": "ignored"})
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	ev, err := e.db.GetEvent(context.Background(), eventID(t, resp))
	if err != nil {
		t.Fatal(err)
	}
	if ev.DedupeKey != "" || ev.Endpoint != "open" {
		t.Fatalf("event = %+v", ev)
	}
}

func TestUnknownEndpoint404(t *testing.T) {
	e := setup(t, 0, cfg)
	for _, p := range []string{"/in/nope", "/in/", "/other"} {
		if resp := post(t, e.srv.URL+p, []byte("x"), nil); resp.StatusCode != http.StatusNotFound {
			t.Fatalf("%s: status = %d", p, resp.StatusCode)
		}
	}
}

func TestOversizeRefused(t *testing.T) {
	t.Run("store cap", func(t *testing.T) {
		e := setup(t, 8, cfg)
		if resp := post(t, e.srv.URL+"/in/open", []byte(strings.Repeat("a", 9)), nil); resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d", resp.StatusCode)
		}
		if n := countEvents(t, e.db); n != 0 {
			t.Fatalf("stored %d events", n)
		}
	})
	t.Run("read limit", func(t *testing.T) {
		c := cfg
		c.MaxBodyBytes = 4
		e := setup(t, 0, c)
		resp := post(t, e.srv.URL+"/in/open", []byte("12345"), nil)
		if resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d", resp.StatusCode)
		}
		if b, _ := io.ReadAll(resp.Body); string(b) != "body too large\n" {
			t.Fatalf("body = %q", b)
		}
		if n := countEvents(t, e.db); n != 0 {
			t.Fatalf("stored %d events", n)
		}
	})
}

func TestInvalidInput400(t *testing.T) {
	c := webhook.Config{Endpoints: []webhook.Endpoint{
		{Name: "open", DedupeHeader: "Delivery-Id"},
	}}
	e := setup(t, 0, c)
	tests := []struct {
		name string
		hdr  http.Header
	}{
		{"content-type NUL", http.Header{"Content-Type": []string{"app\x00json"}}},
		{"content-type invalid UTF-8", http.Header{"Content-Type": []string{"app/\xffjson"}}},
		{"dedupe NUL", http.Header{"Delivery-Id": []string{"d\x00-1"}}},
		{"dedupe invalid UTF-8", http.Header{"Delivery-Id": []string{"d\xff-1"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/in/open", bytes.NewReader([]byte("hi")))
			req.Header = tt.hdr.Clone()
			rr := httptest.NewRecorder()
			e.handler.ServeHTTP(rr, req)
			if rr.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, body %q", rr.Code, rr.Body.String())
			}
			if got := rr.Body.String(); got != "invalid input\n" {
				t.Fatalf("body = %q", got)
			}
			if n := countEvents(t, e.db); n != 0 {
				t.Fatalf("stored %d events", n)
			}
		})
	}
	t.Run("binary body accepted", func(t *testing.T) {
		resp := post(t, e.srv.URL+"/in/open", []byte{0, 1, 0xff}, nil)
		if resp.StatusCode != http.StatusAccepted {
			t.Fatalf("status = %d", resp.StatusCode)
		}
	})
}

func encodeWebhookHeaders(method, path string, hdr http.Header) (string, error) {
	h := make(map[string]string, len(hdr)+2)
	for k, v := range hdr {
		h[k] = strings.Join(v, ", ")
	}
	h[webhook.MethodKey] = method
	h[webhook.PathKey] = path
	if len(h) == 0 {
		return "{}", nil
	}
	b, err := json.Marshal(h)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func headerForEncodedSize(t *testing.T, method, path, key string, want int) http.Header {
	t.Helper()
	hdr := http.Header{}
	hdr.Set(key, "")
	base, err := encodeWebhookHeaders(method, path, hdr)
	if err != nil {
		t.Fatal(err)
	}
	if len(base) > want {
		t.Fatalf("base encoded size %d > want %d (%s)", len(base), want, base)
	}
	hdr.Set(key, strings.Repeat("a", want-len(base)))
	got, err := encodeWebhookHeaders(method, path, hdr)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != want {
		t.Fatalf("encoded len = %d, want %d (%s)", len(got), want, got)
	}
	return hdr
}

func TestOversizeHeadersRefused(t *testing.T) {
	const headerCap = 200
	const path = "/in/open"
	tests := []struct {
		name    string
		size    int
		want413 bool
	}{
		{"exact cap", headerCap, false},
		{"cap plus one", headerCap + 1, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var logs bytes.Buffer
			c := cfg
			c.Logger = zerolog.New(&logs).Level(zerolog.DebugLevel)
			e := setupStore(t, sqlite.Options{MaxHeaderBytes: headerCap, MaxBodyBytes: -1}, c)
			hdr := headerForEncodedSize(t, http.MethodPost, path, "X-Pad", tt.size)
			req := httptest.NewRequest(http.MethodPost, path, strings.NewReader("ok"))
			req.Header = hdr.Clone()
			rec := httptest.NewRecorder()
			e.handler.ServeHTTP(rec, req)
			resp := rec.Result()
			body, _ := io.ReadAll(resp.Body)
			_ = resp.Body.Close()
			if tt.want413 {
				if resp.StatusCode != http.StatusRequestEntityTooLarge {
					t.Fatalf("status = %d, body = %q", resp.StatusCode, body)
				}
				if string(body) != "body too large\n" {
					t.Fatalf("body = %q, want %q", body, "body too large\n")
				}
				if n := countEvents(t, e.db); n != 0 {
					t.Fatalf("stored %d events", n)
				}
				if !strings.Contains(logs.String(), "too large") || !strings.Contains(logs.String(), strconv.Itoa(tt.size)) {
					t.Fatalf("debug log missing size: %s", logs.String())
				}
			} else {
				if resp.StatusCode != http.StatusAccepted {
					t.Fatalf("status = %d, body = %q", resp.StatusCode, body)
				}
				if n := countEvents(t, e.db); n != 1 {
					t.Fatalf("stored %d events, want 1", n)
				}
			}
		})
	}
}

func TestNewValidates(t *testing.T) {
	for _, eps := range [][]webhook.Endpoint{{{Name: ""}}, {{Name: "a/b"}}, {{Name: "a"}, {Name: "a"}}} {
		if _, err := webhook.New(webhook.Config{Endpoints: eps}); err == nil {
			t.Fatalf("New(%v) = nil error", eps)
		}
	}
}

// TestRegisteredSource runs the webhook as a registered Source on a Client.
func TestRegisteredSource(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenDB(ctx, filepath.Join(t.TempDir(), "pk.db"), sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	c, err := postkeep.New(db, postkeep.Options{DisableRetention: true})
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	src, err := webhook.New(webhook.Config{Addr: addr, Endpoints: []webhook.Endpoint{{Name: "open"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.RegisterSource(src); err != nil {
		t.Fatal(err)
	}
	sctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if err := c.Start(sctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Stop(ctx) }()
	var resp *http.Response
	for i := 0; i < 100; i++ {
		resp, err = http.Post("http://"+addr+"/in/open", "text/plain", strings.NewReader("hello"))
		if err == nil {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if n := countEvents(t, db); n != 1 {
		t.Fatalf("stored %d events", n)
	}
}

func TestHTTPServerTimeouts(t *testing.T) {
	srv := webhook.HTTPServer(http.NotFoundHandler())
	if srv.ReadHeaderTimeout != webhook.DefaultReadHeaderTimeout ||
		srv.ReadTimeout != webhook.DefaultReadTimeout ||
		srv.WriteTimeout != webhook.DefaultWriteTimeout ||
		srv.IdleTimeout != webhook.DefaultIdleTimeout ||
		srv.MaxHeaderBytes != webhook.DefaultMaxHeaderBytes {
		t.Fatalf("timeouts: ReadHeader=%s Read=%s Write=%s Idle=%s MaxHeaderBytes=%d",
			srv.ReadHeaderTimeout, srv.ReadTimeout, srv.WriteTimeout, srv.IdleTimeout, srv.MaxHeaderBytes)
	}
}

func TestGetMethodNotAllowed(t *testing.T) {
	e := setup(t, 0, cfg)
	req, err := http.NewRequest(http.MethodGet, e.srv.URL+"/in/open", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d", resp.StatusCode)
	}
}

type countReader struct {
	r io.Reader
	n int
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += n
	return n, err
}

type panicIngester struct{}

func (panicIngester) Ingest(context.Context, store.NewEvent) (store.Event, []store.Job, error) {
	panic("ingest not expected")
}

func TestBadSignatureDoesNotReadBody(t *testing.T) {
	src, err := webhook.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	h := src.Handler(panicIngester{})
	body := bytes.Repeat([]byte("x"), 32*1024)
	for _, tt := range []struct{ name, sig string }{
		{"missing", ""},
		{"legacy hex", strings.Repeat("ab", 32)},
		{"nothex", "zz"},
		{"odd", "abc"},
		{"missing t", "v1=" + strings.Repeat("ab", 32)},
		{"expired", signAt("s3cret", time.Now().Add(-10*time.Minute), body)},
		{"future", signAt("s3cret", time.Now().Add(10*time.Minute), body)},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cr := &countReader{r: bytes.NewReader(body)}
			req := httptest.NewRequest(http.MethodPost, "/in/signed", cr)
			if tt.sig != "" {
				req.Header.Set(webhook.SignatureHeader, tt.sig)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("status = %d", rec.Code)
			}
			if cr.n != 0 {
				t.Fatalf("read %d body bytes", cr.n)
			}
		})
	}
}

// slowReader dribbles one byte at a time and never reaches EOF, so a
// server body deadline has to cut the read off.
type slowReader struct{}

func (slowReader) Read(p []byte) (int, error) {
	time.Sleep(40 * time.Millisecond)
	if len(p) == 0 {
		return 0, nil
	}
	p[0] = 'x'
	return 1, nil
}

func TestSlowlorisBodyCutoff(t *testing.T) {
	c := cfg
	c.BodyTimeout = 150 * time.Millisecond
	e := setup(t, 0, c)
	req, err := http.NewRequest(http.MethodPost, e.srv.URL+"/in/open", slowReader{})
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 2 * time.Second}
	start := time.Now()
	resp, err := client.Do(req)
	elapsed := time.Since(start)
	if elapsed > time.Second {
		t.Fatalf("took %s, body deadline did not fire", elapsed)
	}
	if elapsed < 100*time.Millisecond {
		t.Fatalf("took %s, expected the body deadline to elapse", elapsed)
	}
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 or a client error", resp.StatusCode)
		}
	}
	if n := countEvents(t, e.db); n != 0 {
		t.Fatalf("stored %d events", n)
	}
}

type holdIngester struct {
	entered chan struct{}
	hold    chan struct{}
}

func (h *holdIngester) Ingest(ctx context.Context, _ store.NewEvent) (store.Event, []store.Job, error) {
	h.entered <- struct{}{}
	select {
	case <-h.hold:
		return store.Event{ID: 1}, nil, nil
	case <-ctx.Done():
		return store.Event{}, nil, ctx.Err()
	}
}

func TestIngestSemaphoreSaturates(t *testing.T) {
	c := cfg
	c.MaxConcurrent = 2
	src, err := webhook.New(c)
	if err != nil {
		t.Fatal(err)
	}
	hold := &holdIngester{entered: make(chan struct{}, 2), hold: make(chan struct{})}
	srv := httptest.NewServer(src.Handler(hold))
	t.Cleanup(srv.Close)

	var wg sync.WaitGroup
	errc := make(chan error, 2)
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			resp, err := http.Post(srv.URL+"/in/open", "text/plain", strings.NewReader("ok"))
			if err != nil {
				errc <- err
				return
			}
			resp.Body.Close()
			if resp.StatusCode != http.StatusAccepted {
				errc <- errStatus(resp.StatusCode)
			}
		}()
	}
	for i := 0; i < 2; i++ {
		select {
		case <-hold.entered:
		case <-time.After(2 * time.Second):
			t.Fatal("held requests did not enter ingest")
		}
	}

	resp, err := http.Post(srv.URL+"/in/open", "text/plain", strings.NewReader("late"))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Fatalf("status = %d, want 503", resp.StatusCode)
	}
	if got := resp.Header.Get("Retry-After"); got != "5" {
		t.Fatalf("Retry-After = %q", got)
	}

	close(hold.hold)
	wg.Wait()
	close(errc)
	for err := range errc {
		t.Fatal(err)
	}
}

func errStatus(code int) error {
	return statusError{code: code}
}

type statusError struct{ code int }

func (e statusError) Error() string { return http.StatusText(e.code) }
