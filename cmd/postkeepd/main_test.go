package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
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
	t := strconv.FormatInt(time.Now().Unix(), 10)
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(t))
	m.Write([]byte("."))
	m.Write(body)
	return "t=" + t + ",v1=" + hex.EncodeToString(m.Sum(nil))
}

// startServer runs postkeepd in-process and returns its base URL, the DB
// path, and a stop func that cancels and returns run's error.
func startServer(t *testing.T, endpoints string) (string, string, func() error) {
	t.Helper()
	return startServerWith(t, endpoints, "")
}

// startServerWith is startServer with extra top-level YAML (e.g. routing).
func startServerWith(t *testing.T, endpoints, extra string) (string, string, func() error) {
	t.Helper()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "pk.db")
	if !strings.Contains(extra, "auth:") {
		extra += "auth:\n  disabled: true\n"
	}
	cfg := writeConfig(t, "postkeepd.yaml", fmt.Sprintf(
		"listen: 127.0.0.1:0\ndb: %q\nlog_level: debug\n%swebhook:\n  endpoints:\n%s", dbPath, extra, endpoints))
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
		full, err := db.GetEvent(context.Background(), e.ID)
		if err != nil {
			t.Fatal(err)
		}
		if len(e.Body) != 0 {
			t.Fatalf("ListEvents included body for event %d", e.ID)
		}
		byEP[full.Endpoint] = full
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
		{"bad log level", "log_level: loud\nauth:\n  disabled: true\nwebhook:\n  endpoints:\n    - name: a\n", "log_level"},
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
	p := writeConfig(t, "c.yaml", fmt.Sprintf("listen: %q\ndb: %q\nauth:\n  disabled: true\nwebhook:\n  endpoints:\n    - name: a\n",
		addr, filepath.Join(t.TempDir(), "y.db")))
	err := run(context.Background(), []string{"-config", p}, io.Discard, nil)
	if err == nil || !strings.Contains(err.Error(), "listen") {
		t.Fatalf("err = %v", err)
	}
}

func TestPostkeepdRoutesWebhooksToJobs(t *testing.T) {
	base, dbPath, stop := startServerWith(t,
		"    - name: gh\n      secret: s3cret\n    - name: other\n",
		"routing:\n  rules:\n"+
			"    - name: gh-push\n      source: webhook\n      endpoint: gh\n      headers:\n        X-GitHub-Event: push\n        \":path\": /in/gh\n      kind: gh.push\n      queue: github\n      max_attempts: 1\n"+
			"    - name: gh-any\n      source: webhook\n      endpoint: gh\n      kind: gh.any\n      max_attempts: 1\n")

	post := func(path, body, event string, signed bool) int64 {
		t.Helper()
		req, _ := http.NewRequest(http.MethodPost, base+path, strings.NewReader(body))
		if event != "" {
			req.Header.Set("X-GitHub-Event", event)
		}
		if signed {
			req.Header.Set(webhook.SignatureHeader, sign("s3cret", []byte(body)))
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		var out struct {
			EventID int64 `json:"event_id"`
		}
		if resp.StatusCode != http.StatusAccepted {
			b, _ := io.ReadAll(resp.Body)
			t.Fatalf("POST %s: %d %s", path, resp.StatusCode, b)
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || out.EventID == 0 {
			t.Fatalf("decode event id: %v %+v", err, out)
		}
		return out.EventID
	}
	push := post("/in/gh", `{"ref":"main"}`, "push", true)       // both rules
	issue := post("/in/gh", `{"issue":1}`, "issues", true)       // gh-any only
	none := post("/in/other", `nobody routes me`, "push", false) // no rule

	if err := stop(); err != nil {
		t.Fatalf("graceful stop: %v", err)
	}
	db, err := sqlite.OpenDB(context.Background(), dbPath, sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	ctx := context.Background()

	jobsFor := func(id int64) map[string]store.Job {
		t.Helper()
		if _, err := db.GetEvent(ctx, id); err != nil {
			t.Fatalf("event %d not stored: %v", id, err)
		}
		js, err := db.ListJobsByEvent(ctx, id, 0)
		if err != nil {
			t.Fatal(err)
		}
		m := map[string]store.Job{}
		for _, j := range js {
			if j.EventID == nil || *j.EventID != id {
				t.Fatalf("job %d not linked to event %d: %+v", j.ID, id, j)
			}
			var a postkeep.EventArgs
			if err := json.Unmarshal(j.Args, &a); err != nil || a.EventID != id {
				t.Fatalf("job %d args %s", j.ID, j.Args)
			}
			m[j.Kind] = j
		}
		return m
	}

	got := jobsFor(push)
	if len(got) != 2 || got["gh.push"].Queue != "github" || got["gh.any"].Queue != postkeep.DefaultQueue {
		t.Fatalf("push jobs: %+v", got)
	}
	got = jobsFor(issue)
	if _, ok := got["gh.any"]; len(got) != 1 || !ok {
		t.Fatalf("issue jobs: %+v", got)
	}
	if got := jobsFor(none); len(got) != 0 {
		t.Fatalf("unrouted event got jobs: %+v", got)
	}
}

func TestPostkeepdZeroRulesStoresWithoutJobs(t *testing.T) {
	base, dbPath, stop := startServer(t, "    - name: open\n")
	resp, err := http.Post(base+"/in/open", "text/plain", strings.NewReader("hi"))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
	db, err := sqlite.OpenDB(context.Background(), dbPath, sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	evs, err := db.ListEvents(context.Background(), store.ListEventsOpts{Limit: 10})
	if err != nil || len(evs) != 1 {
		t.Fatalf("events: %v %+v", err, evs)
	}
	js, err := db.ListJobs(context.Background(), store.ListJobsOpts{Limit: 10})
	if err != nil || len(js) != 0 {
		t.Fatalf("jobs: %v %+v", err, js)
	}
}

// PK-34: postkeepd runs the HTTP forwarding worker in-process. A routed
// webhook reaches the configured target with its original body and the
// configured headers only; the inbound Authorization/Cookie never do.
func TestPostkeepdForwardsToHTTPTarget(t *testing.T) {
	type seen struct {
		body string
		hdr  http.Header
	}
	got := make(chan seen, 1)
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got <- seen{string(b), r.Header.Clone()}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer sink.Close()

	base, dbPath, stop := startServerWith(t, "    - name: open\n",
		fmt.Sprintf("targets:\n  - name: sink\n    url: %q\n    allow_private_networks: true\n    headers:\n      X-Sink-Token: configured\n", sink.URL+"/hook")+
			"routing:\n  rules:\n    - source: webhook\n      endpoint: open\n      kind: forward.sink\n      max_attempts: 1\n")

	body := `{"hello":"target"}`
	req, _ := http.NewRequest(http.MethodPost, base+"/in/open", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer inbound-secret")
	req.Header.Set("Cookie", "s=inbound-secret")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted {
		t.Fatalf("status %d", resp.StatusCode)
	}

	var s seen
	select {
	case s = <-got:
	case <-time.After(10 * time.Second):
		t.Fatal("target never received the forwarded event")
	}
	if s.body != body || s.hdr.Get("X-Sink-Token") != "configured" ||
		s.hdr.Get("Authorization") != "" || s.hdr.Get("Cookie") != "" {
		t.Fatalf("target saw body %q headers %v", s.body, s.hdr)
	}

	// The job completes once the 2xx is recorded. Allow a longer window
	// than the HTTP wait: the Pi runner often has other packages in
	// flight, and finalize can lag the observed request.
	ro := openQueryOnly(t, dbPath)
	deadline := time.Now().Add(20 * time.Second)
	for {
		js := listJobs(t, ro)
		if jobCompletedState(js) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("forward job not completed: %s", jobBrief(js))
		}
		time.Sleep(50 * time.Millisecond)
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
}

// openQueryOnly opens one read-only handle on the server's live database.
// It does not take a writer or run migrations.
func openQueryOnly(t *testing.T, dbPath string) *sql.DB {
	t.Helper()
	q := url.Values{}
	q.Set("_query_only", "on")
	q.Set("_busy_timeout", "5000")
	db, err := sql.Open("sqlite", dbPath+"?"+q.Encode())
	if err != nil {
		t.Fatal(err)
	}
	if err := db.PingContext(context.Background()); err != nil {
		_ = db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func listJobs(t *testing.T, db *sql.DB) []store.Job {
	t.Helper()
	rows, err := db.QueryContext(context.Background(), `SELECT id, kind, state, attempt, last_error FROM jobs ORDER BY created_at, id`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var js []store.Job
	for rows.Next() {
		var j store.Job
		if err := rows.Scan(&j.ID, &j.Kind, &j.State, &j.Attempt, &j.LastError); err != nil {
			t.Fatal(err)
		}
		js = append(js, j)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return js
}

func jobCompletedState(js []store.Job) bool {
	return len(js) == 1 && js[0].Kind == "forward.sink" && js[0].State == store.JobStateCompleted
}

func jobBrief(js []store.Job) string {
	if len(js) == 0 {
		return "no jobs"
	}
	parts := make([]string, 0, len(js))
	for _, j := range js {
		parts = append(parts, fmt.Sprintf("id=%d kind=%s state=%s attempt=%d last_error=%q", j.ID, j.Kind, j.State, j.Attempt, j.LastError))
	}
	return strings.Join(parts, "; ")
}

// Parker review 1, P1: a malformed target URL fails startup without the
// URL's secrets reaching the returned error or stderr.
func TestRunMalformedTargetURLRedacted(t *testing.T) {
	const pathSecret, querySecret = "PathSecret7f3a9", "QuerySecret0b1c2"
	for _, raw := range []string{
		"https://hooks.example.com:" + pathSecret + "/x?token=" + querySecret,
		"https://hooks.example.com/" + pathSecret + "%zz?token=" + querySecret,
	} {
		p := writeConfig(t, "c.yaml", fmt.Sprintf(
			"log_level: debug\ndb: %q\nwebhook:\n  endpoints:\n    - name: a\ntargets:\n  - name: hook\n    url: %q\n",
			filepath.Join(t.TempDir(), "x.db"), raw))
		stderr := &syncBuf{}
		err := run(context.Background(), []string{"-config", p}, stderr, func(string) { t.Error("started") })
		if err == nil || !strings.Contains(err.Error(), "malformed") {
			t.Fatalf("%q: err = %v", raw, err)
		}
		for _, s := range []string{err.Error(), stderr.String()} {
			if strings.Contains(s, pathSecret) || strings.Contains(s, querySecret) {
				t.Fatalf("%q: secret leaked: %s", raw, s)
			}
		}
	}
}

func TestStoreOptionsWiresWebhookCaps(t *testing.T) {
	opts := storeOptions(Config{Webhook: WebhookConfig{MaxBodyBytes: 42}})
	if opts.MaxBodyBytes != 42 {
		t.Fatalf("MaxBodyBytes = %d, want 42", opts.MaxBodyBytes)
	}
	if opts.MaxHeaderBytes != 0 {
		t.Fatalf("MaxHeaderBytes = %d, want 0 so OpenDB applies the 64 KiB default", opts.MaxHeaderBytes)
	}

	db, err := sqlite.OpenDB(context.Background(), filepath.Join(t.TempDir(), "pk.db"), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	ctx := context.Background()
	if _, err := db.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "e", Body: make([]byte, 42)}); err != nil {
		t.Fatalf("body at cap: %v", err)
	}
	_, err = db.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "e", Body: make([]byte, 43)})
	if !errors.Is(err, store.ErrBodyTooLarge) {
		t.Fatalf("body cap+1 err = %v", err)
	}

	zero := storeOptions(Config{})
	db2, err := sqlite.OpenDB(context.Background(), filepath.Join(t.TempDir(), "pk2.db"), zero)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db2.Close() })
	okHeaders := headersOfEncodedSize(t, sqlite.DefaultMaxHeaderBytes)
	if _, err := db2.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "e", Headers: okHeaders}); err != nil {
		t.Fatalf("default header cap: %v", err)
	}
	_, err = db2.InsertEvent(ctx, store.NewEvent{
		Source: "webhook", Endpoint: "e", Headers: headersOfEncodedSize(t, sqlite.DefaultMaxHeaderBytes+1),
	})
	if !errors.Is(err, store.ErrHeadersTooLarge) {
		t.Fatalf("default header cap+1 err = %v", err)
	}
}

func headersOfEncodedSize(t *testing.T, n int) map[string]string {
	t.Helper()
	const overhead = 8 // {"H":""}
	if n < overhead {
		t.Fatalf("encoded size %d is below the minimum non-empty encoding (%d)", n, overhead)
	}
	h := map[string]string{"H": strings.Repeat("a", n-overhead)}
	b, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	if len(b) != n {
		t.Fatalf("encoded len = %d, want %d (%s)", len(b), n, b)
	}
	return h
}

func TestPostkeepdWiresMaxBodyBytes(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "pk.db")
	cfg := writeConfig(t, "postkeepd.yaml", fmt.Sprintf(
		"listen: 127.0.0.1:0\ndb: %q\nlog_level: debug\nauth:\n  disabled: true\nwebhook:\n  max_body_bytes: 8\n  endpoints:\n    - name: open\n", dbPath))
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
	t.Cleanup(func() {
		cancel()
		if err := <-errc; err != nil {
			t.Errorf("run: %v", err)
		}
	})
	base := "http://" + addr

	over, err := http.DefaultClient.Post(base+"/in/open", "text/plain", strings.NewReader("123456789"))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(over.Body)
	_ = over.Body.Close()
	if over.StatusCode != http.StatusRequestEntityTooLarge || string(b) != "body too large\n" {
		t.Fatalf("oversize: status = %d body = %q", over.StatusCode, b)
	}

	ok, err := http.DefaultClient.Post(base+"/in/open", "text/plain", strings.NewReader("12345678"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.ReadAll(ok.Body)
	_ = ok.Body.Close()
	if ok.StatusCode != http.StatusAccepted {
		t.Fatalf("at cap: status = %d", ok.StatusCode)
	}
}

func TestPostkeepdHealthMetricsAndJSONLogs(t *testing.T) {
	got := make(chan struct{}, 1)
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		select {
		case got <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(sink.Close)

	base, dbPath, stop := startServerWith(t, "    - name: open\n",
		fmt.Sprintf("targets:\n  - name: sink\n    url: %q\n    allow_private_networks: true\n", sink.URL+"/hook")+
			"routing:\n  rules:\n    - source: webhook\n      endpoint: open\n      kind: forward.sink\n      max_attempts: 1\n")

	get := func(path string) *http.Response {
		t.Helper()
		resp, err := http.Get(base + path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}

	if resp := get("/healthz"); resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("healthz: %d %s", resp.StatusCode, b)
	}
	resp := get("/readyz")
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK || string(b) != "ok\n" {
		t.Fatalf("readyz = %d %q", resp.StatusCode, b)
	}

	req, _ := http.NewRequest(http.MethodPost, base+"/in/open", strings.NewReader(`{"n":1}`))
	req.Header.Set("Content-Type", "application/json")
	ir, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = ir.Body.Close()
	if ir.StatusCode != http.StatusAccepted {
		t.Fatalf("ingest: %d", ir.StatusCode)
	}

	select {
	case <-got:
	case <-time.After(10 * time.Second):
		t.Fatal("target never received the event")
	}
	ro := openQueryOnly(t, dbPath)
	deadline := time.Now().Add(20 * time.Second)
	for {
		js := listJobs(t, ro)
		if jobCompletedState(js) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("forward job not completed: %s", jobBrief(js))
		}
		time.Sleep(50 * time.Millisecond)
	}

	resp = get("/metrics")
	mb, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("metrics: %d", resp.StatusCode)
	}
	text := string(mb)
	for _, name := range []string{
		"postkeep_events_ingested_total",
		"postkeep_queue_depth",
		"postkeep_jobs_completed_total",
		"postkeep_job_duration_seconds",
		"postkeep_http_target_attempt_duration_seconds",
	} {
		if !strings.Contains(text, name) {
			t.Fatalf("metrics missing %s:\n%s", name, text)
		}
	}
	if !strings.Contains(text, `source="webhook"`) {
		t.Fatalf("ingested series missing source=webhook:\n%s", text)
	}
	if err := stop(); err != nil {
		t.Fatal(err)
	}
}

func TestPostkeepdLogsJSON(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "pk.db")
	cfg := writeConfig(t, "postkeepd.yaml", fmt.Sprintf(
		"listen: 127.0.0.1:0\ndb: %q\nlog_level: info\nauth:\n  disabled: true\nwebhook:\n  endpoints:\n    - name: open\n", dbPath))
	ctx, cancel := context.WithCancel(context.Background())
	addrc := make(chan string, 1)
	errc := make(chan error, 1)
	logs := &syncBuf{}
	go func() { errc <- run(ctx, []string{"-config", cfg}, logs, func(a string) { addrc <- a }) }()
	select {
	case <-addrc:
	case err := <-errc:
		cancel()
		t.Fatalf("run: %v\n%s", err, logs)
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("server did not start")
	}
	cancel()
	if err := <-errc; err != nil {
		t.Fatalf("stop: %v\n%s", err, logs)
	}
	got := logs.String()
	var n int
	for _, line := range strings.Split(got, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		n++
		if !strings.HasPrefix(line, "{") || !strings.Contains(line, `"service":"postkeepd"`) {
			t.Fatalf("non-JSON log line: %s", line)
		}
	}
	if n == 0 || !strings.Contains(got, `"message":"postkeepd listening"`) {
		t.Fatalf("missing JSON listening line (%d lines): %s", n, got)
	}
}
