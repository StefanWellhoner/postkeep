package webhook_test

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source/webhook"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

type env struct {
	db  *sqlite.DB
	srv *httptest.Server
}

func setup(t *testing.T, storeMax int64, cfg webhook.Config) env {
	t.Helper()
	ctx := context.Background()
	db, err := sqlite.OpenDB(ctx, filepath.Join(t.TempDir(), "pk.db"), sqlite.Options{MaxBodyBytes: storeMax})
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
	return env{db: db, srv: srv}
}

func sign(secret string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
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
		if resp := post(t, e.srv.URL+"/in/open", []byte("12345"), nil); resp.StatusCode != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d", resp.StatusCode)
		}
		if n := countEvents(t, e.db); n != 0 {
			t.Fatalf("stored %d events", n)
		}
	})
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
