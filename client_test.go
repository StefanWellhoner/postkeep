package postkeep_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	sdkmetric "go.opentelemetry.io/otel/sdk/metric"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

// syncBuf is a goroutine-safe log sink.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

func openDB(t *testing.T) *sqlite.DB {
	t.Helper()
	db, err := sqlite.OpenDB(context.Background(), filepath.Join(t.TempDir(), "pk.db"), sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func newClient(t *testing.T, db store.Store, opts postkeep.Options) *postkeep.Client {
	t.Helper()
	if opts.PollInterval == 0 {
		opts.PollInterval = 10 * time.Millisecond
	}
	if opts.RetryBackoff == nil {
		opts.RetryBackoff = func(int) time.Duration { return 0 }
	}
	c, err := postkeep.New(db, opts)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func start(t *testing.T, c *postkeep.Client) {
	t.Helper()
	if err := c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Stop(context.Background()) })
}

// waitState polls until job id reaches state.
func waitState(t *testing.T, db store.Store, id int64, want store.JobState) store.Job {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		j, err := db.GetJob(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if j.State == want {
			return j
		}
		if time.Now().After(deadline) {
			t.Fatalf("job %d state = %s, want %s (last error %q)", id, j.State, want, j.LastError)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

type args struct {
	N int `json:"n"`
}

func TestNewRejectsNilStore(t *testing.T) {
	if _, err := postkeep.New(nil, postkeep.Options{}); err == nil {
		t.Fatal("want error")
	}
}

func TestEnqueueRunsTypedWorker(t *testing.T) {
	db := openDB(t)
	reader := sdkmetric.NewManualReader()
	c := newClient(t, db, postkeep.Options{
		MeterProvider: sdkmetric.NewMeterProvider(sdkmetric.WithReader(reader)),
	})
	got := make(chan int, 1)
	var seen store.Job
	if err := postkeep.Register(c, "double", func(ctx context.Context, a args) error {
		seen, _ = postkeep.JobFromContext(ctx)
		got <- a.N * 2
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	start(t, c)
	j, err := c.Enqueue(context.Background(), "double", args{N: 21}, postkeep.EnqueueOpts{Queue: "math"})
	if err != nil {
		t.Fatal(err)
	}
	if v := <-got; v != 42 {
		t.Fatalf("handler got %d", v)
	}
	waitState(t, db, j.ID, store.JobStateCompleted)
	if seen.ID != j.ID || seen.Queue != "math" || seen.Attempt != 1 {
		t.Fatalf("JobFromContext = %+v", seen)
	}
	var rm metricdata.ResourceMetrics
	if err := reader.Collect(context.Background(), &rm); err != nil {
		t.Fatal(err)
	}
	var total int64
	for _, sm := range rm.ScopeMetrics {
		for _, m := range sm.Metrics {
			if m.Name == postkeep.MetricJobsCompleted {
				for _, dp := range m.Data.(metricdata.Sum[int64]).DataPoints {
					total += dp.Value
				}
			}
		}
	}
	if total != 1 {
		t.Fatalf("%s = %d, want 1", postkeep.MetricJobsCompleted, total)
	}
}

func TestPicksUpJobsEnqueuedBeforeStart(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{Queues: []string{"pre"}})
	var ran atomic.Int32
	_ = postkeep.Register(c, "k", func(context.Context, args) error { ran.Add(1); return nil })
	ids := []int64{}
	for range 3 {
		j, err := db.EnqueueJob(context.Background(), store.NewJob{Queue: "pre", Kind: "k", Args: []byte(`{}`)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, j.ID)
	}
	start(t, c)
	for _, id := range ids {
		waitState(t, db, id, store.JobStateCompleted)
	}
	if ran.Load() != 3 {
		t.Fatalf("ran = %d", ran.Load())
	}
}

func TestRetryThenSucceed(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{})
	var calls atomic.Int32
	_ = postkeep.Register(c, "flaky", func(context.Context, args) error {
		if calls.Add(1) == 1 {
			return errors.New("first try fails")
		}
		return nil
	})
	start(t, c)
	j, _ := c.Enqueue(context.Background(), "flaky", args{}, postkeep.EnqueueOpts{MaxAttempts: 3})
	j = waitState(t, db, j.ID, store.JobStateCompleted)
	if j.Attempt != 2 {
		t.Fatalf("attempt = %d, want 2", j.Attempt)
	}
	atts, _ := db.ListAttempts(context.Background(), j.ID, 0)
	if len(atts) != 2 || atts[0].Error != "first try fails" || atts[1].Error != "" {
		t.Fatalf("attempts = %+v", atts)
	}
}

func TestFailsAfterMaxAttempts(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{})
	var calls atomic.Int32
	_ = postkeep.Register(c, "bad", func(context.Context, args) error { calls.Add(1); return errors.New("nope") })
	start(t, c)
	j, _ := c.Enqueue(context.Background(), "bad", args{}, postkeep.EnqueueOpts{MaxAttempts: 2})
	j = waitState(t, db, j.ID, store.JobStateFailed)
	if calls.Load() != 2 || j.LastError != "nope" {
		t.Fatalf("calls = %d, last error %q", calls.Load(), j.LastError)
	}
}

func TestPermanentFailures(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{})
	var calls atomic.Int32
	_ = postkeep.Register(c, "typed", func(context.Context, args) error { calls.Add(1); return nil })
	_ = postkeep.Register(c, "panics", func(context.Context, args) error { panic("kaboom") })
	start(t, c)
	ctx := context.Background()

	// Undecodable args never reach the handler and are not retried.
	bad, _ := db.EnqueueJob(ctx, store.NewJob{Queue: postkeep.DefaultQueue, Kind: "typed", Args: []byte(`{"n":"x"}`), MaxAttempts: 5})
	// Unknown kinds fail permanently.
	unk, _ := c.Enqueue(ctx, "nobody", args{}, postkeep.EnqueueOpts{MaxAttempts: 5})
	// Panics become errors.
	pan, _ := c.Enqueue(ctx, "panics", args{}, postkeep.EnqueueOpts{})

	if j := waitState(t, db, bad.ID, store.JobStateFailed); j.Attempt != 1 || !strings.Contains(j.LastError, "decode args") {
		t.Fatalf("bad args job = %+v", j)
	}
	if j := waitState(t, db, unk.ID, store.JobStateFailed); j.Attempt != 1 || !strings.Contains(j.LastError, `no worker registered for kind "nobody"`) {
		t.Fatalf("unknown kind job = %+v", j)
	}
	if j := waitState(t, db, pan.ID, store.JobStateFailed); !strings.Contains(j.LastError, "panic: kaboom") {
		t.Fatalf("panic job = %+v", j)
	}
	if calls.Load() != 0 {
		t.Fatal("handler ran with bad args")
	}
}

func TestPermanentErrorSkipsRetries(t *testing.T) {
	if postkeep.Permanent(nil) != nil {
		t.Fatal("Permanent(nil) != nil")
	}
	sentinel := errors.New("bad target")
	if !errors.Is(postkeep.Permanent(fmt.Errorf("wrap: %w", sentinel)), sentinel) {
		t.Fatal("Permanent hides the wrapped error")
	}

	db := openDB(t)
	c := newClient(t, db, postkeep.Options{})
	var calls atomic.Int32
	_ = postkeep.Register(c, "perm", func(context.Context, args) error {
		calls.Add(1)
		return postkeep.Permanent(sentinel)
	})
	start(t, c)
	j, _ := c.Enqueue(context.Background(), "perm", args{}, postkeep.EnqueueOpts{MaxAttempts: 5})
	j = waitState(t, db, j.ID, store.JobStateFailed)
	if calls.Load() != 1 || j.Attempt != 1 || j.LastError != "bad target" {
		t.Fatalf("calls = %d, job = %+v", calls.Load(), j)
	}
}

func TestRegisterValidation(t *testing.T) {
	c := newClient(t, openDB(t), postkeep.Options{})
	fn := func(context.Context, args) error { return nil }
	if err := postkeep.Register(c, "", fn); err == nil {
		t.Fatal("empty kind accepted")
	}
	if err := postkeep.Register[args](c, "k", nil); err == nil {
		t.Fatal("nil handler accepted")
	}
	if err := postkeep.Register(c, "k", fn); err != nil {
		t.Fatal(err)
	}
	if err := postkeep.Register(c, "k", fn); !errors.Is(err, postkeep.ErrDuplicateKind) {
		t.Fatalf("dup = %v", err)
	}
	if _, err := c.Enqueue(context.Background(), "", args{}, postkeep.EnqueueOpts{}); err == nil {
		t.Fatal("enqueue without kind accepted")
	}
	if _, err := c.Enqueue(context.Background(), "k", make(chan int), postkeep.EnqueueOpts{}); err == nil {
		t.Fatal("unencodable args accepted")
	}
}

func TestStartStopLifecycle(t *testing.T) {
	c := newClient(t, openDB(t), postkeep.Options{DisableRetention: true})
	ctx := context.Background()
	if err := c.Stop(ctx); !errors.Is(err, postkeep.ErrNotStarted) {
		t.Fatalf("Stop before Start = %v", err)
	}
	if err := c.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Start(ctx); !errors.Is(err, postkeep.ErrStarted) {
		t.Fatalf("second Start = %v", err)
	}
	if err := c.Stop(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.Stop(ctx); err != nil {
		t.Fatalf("second Stop = %v", err)
	}
	if err := c.Start(ctx); !errors.Is(err, postkeep.ErrStarted) {
		t.Fatalf("Start after Stop = %v", err)
	}
}

func TestStopWaitsForRunningHandler(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{})
	started := make(chan struct{})
	release := make(chan struct{})
	_ = postkeep.Register(c, "slow", func(context.Context, args) error {
		close(started)
		<-release
		return nil
	})
	if err := c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	j, _ := c.Enqueue(context.Background(), "slow", args{}, postkeep.EnqueueOpts{})
	<-started
	stopped := make(chan error)
	go func() { stopped <- c.Stop(context.Background()) }()
	select {
	case err := <-stopped:
		t.Fatalf("Stop returned while handler running: %v", err)
	case <-time.After(30 * time.Millisecond):
	}
	close(release)
	if err := <-stopped; err != nil {
		t.Fatal(err)
	}
	if j, _ = db.GetJob(context.Background(), j.ID); j.State != store.JobStateCompleted {
		t.Fatalf("state = %s", j.State)
	}
}

func TestStopDeadlineCancelsHandler(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{})
	started := make(chan struct{})
	_ = postkeep.Register(c, "stuck", func(ctx context.Context, _ args) error {
		close(started)
		<-ctx.Done()
		return ctx.Err()
	})
	if err := c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	j, _ := c.Enqueue(context.Background(), "stuck", args{}, postkeep.EnqueueOpts{})
	<-started
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()
	if err := c.Stop(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Stop = %v", err)
	}
	if j, _ = db.GetJob(context.Background(), j.ID); j.State != store.JobStateFailed {
		t.Fatalf("state = %s", j.State)
	}
}

func TestRoutingAndReplay(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{})
	ctx := context.Background()
	for _, r := range []postkeep.Rule{
		{Name: "all webhooks", Source: "webhook", Kind: "audit"},
		{Name: "gh push", Source: "webhook", Endpoint: "github", Headers: map[string]string{"X-GitHub-Event": "push"}, Kind: "deploy", Queue: "deploys", MaxAttempts: 3},
		{Name: "kafka", Source: "kafka", Kind: "never"},
	} {
		if err := c.AddRule(r); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.AddRule(postkeep.Rule{Kind: "x"}); err == nil {
		t.Fatal("rule without source accepted")
	}
	if err := c.AddRule(postkeep.Rule{Source: "x"}); err == nil {
		t.Fatal("rule without kind accepted")
	}

	var mu sync.Mutex
	seen := map[string][]int64{}
	for _, k := range []string{"audit", "deploy"} {
		_ = postkeep.Register(c, k, func(ctx context.Context, a postkeep.EventArgs) error {
			j, _ := postkeep.JobFromContext(ctx)
			if j.EventID == nil || *j.EventID != a.EventID {
				return errors.New("event id mismatch")
			}
			if _, err := c.Store().GetEvent(ctx, a.EventID); err != nil {
				return err
			}
			mu.Lock()
			seen[k] = append(seen[k], a.EventID)
			mu.Unlock()
			return nil
		})
	}

	push, jobs, err := c.Ingest(ctx, store.NewEvent{Source: "webhook", Endpoint: "github", ContentType: "application/json",
		Headers: map[string]string{"x-github-event": "push"}, Body: []byte(`{}`)})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 2 || jobs[0].Kind != "audit" || jobs[0].Queue != postkeep.DefaultQueue ||
		jobs[1].Kind != "deploy" || jobs[1].Queue != "deploys" || jobs[1].MaxAttempts != 3 {
		t.Fatalf("jobs = %+v", jobs)
	}
	_, jobs, _ = c.Ingest(ctx, store.NewEvent{Source: "webhook", Endpoint: "github", ContentType: "application/json",
		Headers: map[string]string{"X-GitHub-Event": "issues"}, Body: []byte(`{}`)})
	if len(jobs) != 1 || jobs[0].Kind != "audit" {
		t.Fatalf("header mismatch jobs = %+v", jobs)
	}
	_, jobs, _ = c.Ingest(ctx, store.NewEvent{Source: "manual", ContentType: "text/plain", Body: []byte(`x`)})
	if len(jobs) != 0 {
		t.Fatalf("unmatched jobs = %+v", jobs)
	}

	replayed, err := c.Replay(ctx, push.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(replayed) != 2 {
		t.Fatalf("replay jobs = %+v", replayed)
	}
	all, _ := db.ListJobsByEvent(ctx, push.ID, 0)
	if len(all) != 4 {
		t.Fatalf("event jobs = %d, want 4", len(all))
	}
	if _, err := c.Replay(ctx, 9999); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("replay unknown = %v", err)
	}

	start(t, c)
	for _, j := range all {
		waitState(t, db, j.ID, store.JobStateCompleted)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen["audit"]) != 3 || len(seen["deploy"]) != 2 {
		t.Fatalf("seen = %v", seen)
	}
}

func TestIngestRoundTripsDedupeKey(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{})
	ctx := context.Background()
	in := store.NewEvent{Source: "webhook", Endpoint: "github", ContentType: "application/json",
		Body: []byte(`{}`), DedupeKey: "delivery-42"}
	ev, _, err := c.Ingest(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if ev.DedupeKey != "delivery-42" {
		t.Fatalf("returned DedupeKey = %q", ev.DedupeKey)
	}
	got, err := c.Store().GetEvent(ctx, ev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.DedupeKey != "delivery-42" {
		t.Fatalf("stored DedupeKey = %q", got.DedupeKey)
	}
}

// A redelivery returns the original event, bumps DuplicateCount and enqueues
// no jobs; an empty key is never coalesced (ADR-0007).
func TestIngestSuppressesRedelivery(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{})
	if err := c.AddRule(postkeep.Rule{Name: "all", Source: "webhook", Kind: "deliver"}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	in := store.NewEvent{Source: "webhook", Endpoint: "github", ContentType: "application/json",
		Body: []byte(`{"n":1}`), DedupeKey: "delivery-42"}
	ev, jobs, err := c.Ingest(ctx, in)
	if err != nil || len(jobs) != 1 || ev.DuplicateCount != 0 {
		t.Fatalf("first: count=%d jobs=%d err=%v", ev.DuplicateCount, len(jobs), err)
	}
	in.Body = []byte(`{"n":2}`)
	dup, jobs, err := c.Ingest(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if dup.ID != ev.ID || dup.DuplicateCount != 1 || len(jobs) != 0 || string(dup.Body) != `{"n":1}` {
		t.Fatalf("redelivery = id %d count %d jobs %d body %q", dup.ID, dup.DuplicateCount, len(jobs), dup.Body)
	}
	in.DedupeKey = ""
	a, ja, err := c.Ingest(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	b, jb, err := c.Ingest(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if a.ID == b.ID || len(ja) != 1 || len(jb) != 1 {
		t.Fatalf("empty key: ids %d/%d jobs %d/%d, want distinct events with one job each", a.ID, b.ID, len(ja), len(jb))
	}
}

func TestRuleMatches(t *testing.T) {
	r := postkeep.Rule{Source: "webhook", Endpoint: "e", Headers: map[string]string{"A": "1"}}
	ev := store.Event{Source: "webhook", Endpoint: "e", Headers: map[string]string{"a": "1"}}
	if !r.Matches(ev) {
		t.Fatal("want match")
	}
	for _, e := range []store.Event{
		{Source: "other", Endpoint: "e", Headers: map[string]string{"A": "1"}},
		{Source: "webhook", Endpoint: "f", Headers: map[string]string{"A": "1"}},
		{Source: "webhook", Endpoint: "e", Headers: map[string]string{"A": "2"}},
		{Source: "webhook", Endpoint: "e"},
	} {
		if r.Matches(e) {
			t.Fatalf("unexpected match %+v", e)
		}
	}
}

func TestStartRunsRetentionByDefault(t *testing.T) {
	ctx := context.Background()
	for _, disable := range []bool{false, true} {
		db := openDB(t)
		old, err := db.InsertEvent(ctx, store.NewEvent{Source: "webhook", ContentType: "text/plain",
			Body: []byte(`x`), CreatedAt: time.Now().Add(-8 * 24 * time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		var logs syncBuf
		c := newClient(t, db, postkeep.Options{Logger: zerolog.New(&logs), DisableRetention: disable})
		if err := c.Start(ctx); err != nil {
			t.Fatal(err)
		}
		deadline := time.Now().Add(2 * time.Second)
		for !strings.Contains(logs.String(), `"retention purge"`) && time.Now().Before(deadline) && !disable {
			time.Sleep(2 * time.Millisecond)
		}
		if disable {
			time.Sleep(50 * time.Millisecond)
		}
		if err := c.Stop(ctx); err != nil {
			t.Fatal(err)
		}
		_, err = db.GetEvent(ctx, old.ID)
		purged := errors.Is(err, store.ErrNotFound)
		if purged == disable {
			t.Fatalf("disable=%v: purged=%v (err %v) logs=%s", disable, purged, err, logs.String())
		}
		if !disable && !strings.Contains(logs.String(), `"component":"retention"`) {
			t.Fatalf("retention log missing component: %s", logs.String())
		}
	}
}

func TestRescueExpiredLease(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	j, _ := db.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k", Args: []byte(`{}`), MaxAttempts: 2})
	// A dead worker claimed the job with a short lease.
	if _, err := db.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "dead", Lease: time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	c := newClient(t, db, postkeep.Options{Queues: []string{"q"}, RescueInterval: 5 * time.Millisecond})
	_ = postkeep.Register(c, "k", func(context.Context, args) error { return nil })
	start(t, c)
	if j = waitState(t, db, j.ID, store.JobStateCompleted); j.Attempt != 2 {
		t.Fatalf("attempt = %d", j.Attempt)
	}
}

func TestRescueExpiredLeaseAtMaxAttempts(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	j, err := db.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k", Args: []byte(`{}`), MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	// Dead worker holds the only attempt under a tiny lease.
	if _, err := db.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "dead", Lease: time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	var ran atomic.Int32
	c := newClient(t, db, postkeep.Options{Queues: []string{"q"}, RescueInterval: 5 * time.Millisecond})
	_ = postkeep.Register(c, "k", func(context.Context, args) error {
		ran.Add(1)
		return nil
	})
	start(t, c)
	j = waitState(t, db, j.ID, store.JobStateFailed)
	if j.LastError != "lease expired" {
		t.Fatalf("LastError = %q, want %q", j.LastError, "lease expired")
	}
	if ran.Load() != 0 {
		t.Fatal("handler ran after max-attempt rescue fail")
	}
	atts, err := db.ListAttempts(ctx, j.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(atts) != 1 || atts[0].Error != "lease expired" {
		t.Fatalf("attempts = %+v", atts)
	}
}

func TestScheduledJobRunsAfterDue(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{})
	var ran atomic.Int32
	_ = postkeep.Register(c, "later", func(context.Context, args) error { ran.Add(1); return nil })
	start(t, c)

	due := time.Now().Add(80 * time.Millisecond)
	j, err := c.Enqueue(context.Background(), "later", args{}, postkeep.EnqueueOpts{ScheduledAt: due})
	if err != nil {
		t.Fatal(err)
	}
	// Before due: must stay pending (not claimed / completed early).
	for time.Now().Before(due.Add(-15 * time.Millisecond)) {
		got, err := db.GetJob(context.Background(), j.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != store.JobStatePending {
			t.Fatalf("before due: state = %s, want pending", got.State)
		}
		time.Sleep(5 * time.Millisecond)
	}
	waitState(t, db, j.ID, store.JobStateCompleted)
	if ran.Load() != 1 {
		t.Fatalf("ran = %d", ran.Load())
	}
}

func TestCancelPendingJob(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{})
	var ran atomic.Int32
	_ = postkeep.Register(c, "hold", func(context.Context, args) error { ran.Add(1); return nil })
	start(t, c)

	// Far-future schedule keeps the job pending until we cancel it.
	j, err := c.Enqueue(context.Background(), "hold", args{}, postkeep.EnqueueOpts{
		ScheduledAt: time.Now().Add(time.Hour),
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.Cancel(context.Background(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != store.JobStateCancelled {
		t.Fatalf("Cancel returned state %s", got.State)
	}
	waitState(t, db, j.ID, store.JobStateCancelled)
	time.Sleep(30 * time.Millisecond) // give claim loop a beat
	if ran.Load() != 0 {
		t.Fatal("handler ran after cancel")
	}
}

func TestCancelRunningJob(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{Workers: 1})
	entered := make(chan struct{})
	release := make(chan struct{})
	_ = postkeep.Register(c, "block", func(ctx context.Context, _ args) error {
		close(entered)
		select {
		case <-release:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	})
	start(t, c)

	j, err := c.Enqueue(context.Background(), "block", args{}, postkeep.EnqueueOpts{})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not start")
	}
	got, err := c.Cancel(context.Background(), j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != store.JobStateCancelled {
		t.Fatalf("Cancel returned state %s", got.State)
	}
	close(release)
	waitState(t, db, j.ID, store.JobStateCancelled)
}

func TestPauseAndResumeQueue(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	c := newClient(t, db, postkeep.Options{Queues: []string{"ctl"}, Workers: 1})
	var ran atomic.Int32
	_ = postkeep.Register(c, "work", func(context.Context, args) error { ran.Add(1); return nil })
	start(t, c)

	if _, err := db.EnsureQueue(ctx, "ctl"); err != nil {
		t.Fatal(err)
	}
	q, err := c.PauseQueue(ctx, "ctl")
	if err != nil {
		t.Fatal(err)
	}
	if !q.Paused {
		t.Fatalf("PauseQueue returned %+v, want paused", q)
	}

	j, err := c.Enqueue(ctx, "work", args{}, postkeep.EnqueueOpts{Queue: "ctl"})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(100 * time.Millisecond)
	for time.Now().Before(deadline) {
		got, err := db.GetJob(ctx, j.ID)
		if err != nil {
			t.Fatal(err)
		}
		if got.State != store.JobStatePending {
			t.Fatalf("while paused: state = %s, want pending", got.State)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if ran.Load() != 0 {
		t.Fatal("handler ran while queue paused")
	}

	q, err = c.ResumeQueue(ctx, "ctl")
	if err != nil {
		t.Fatal(err)
	}
	if q.Paused {
		t.Fatalf("ResumeQueue returned %+v, want not paused", q)
	}
	waitState(t, db, j.ID, store.JobStateCompleted)
	if ran.Load() != 1 {
		t.Fatalf("ran = %d", ran.Load())
	}
}

func TestCancelUnknownJob(t *testing.T) {
	c := newClient(t, openDB(t), postkeep.Options{})
	_, err := c.Cancel(context.Background(), 999999)
	if err == nil || !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("err = %v, want ErrNotFound", err)
	}
	if !strings.Contains(err.Error(), "postkeep: cancel job") {
		t.Fatalf("err = %v, want postkeep: prefix", err)
	}
}

func TestRetryFailedJob(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	c := newClient(t, db, postkeep.Options{Workers: 1, DisableRetention: true})
	var ran atomic.Int32
	_ = postkeep.Register(c, "work", func(context.Context, args) error {
		if ran.Add(1) == 1 {
			return errors.New("boom")
		}
		return nil
	})
	j, err := c.Enqueue(ctx, "work", args{}, postkeep.EnqueueOpts{MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	start(t, c)
	waitState(t, db, j.ID, store.JobStateFailed)

	got, err := c.Retry(ctx, j.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != store.JobStatePending {
		t.Fatalf("Retry returned state %s, want pending", got.State)
	}
	if got.Attempt != 1 || got.MaxAttempts != 2 {
		t.Fatalf("Retry budget = attempt %d max %d, want 1 and 2", got.Attempt, got.MaxAttempts)
	}
	if got.LastError != "" {
		t.Fatalf("LastError = %q, want empty", got.LastError)
	}
	waitState(t, db, j.ID, store.JobStateCompleted)
	if ran.Load() != 2 {
		t.Fatalf("ran = %d, want 2", ran.Load())
	}
	as, err := db.ListAttempts(ctx, j.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(as) != 2 || as[0].Number != 1 || as[1].Number != 2 {
		t.Fatalf("attempts = %+v, want numbers 1 and 2", as)
	}
}

func TestRetryIneligibleAndUnknown(t *testing.T) {
	db := openDB(t)
	ctx := context.Background()
	c := newClient(t, db, postkeep.Options{DisableRetention: true})

	t.Run("unknown", func(t *testing.T) {
		_, err := c.Retry(ctx, 999999)
		if err == nil || !errors.Is(err, store.ErrNotFound) {
			t.Fatalf("err = %v, want ErrNotFound", err)
		}
		if !strings.Contains(err.Error(), "postkeep: retry job") {
			t.Fatalf("err = %v, want postkeep: prefix", err)
		}
	})

	t.Run("pending", func(t *testing.T) {
		j, err := c.Enqueue(ctx, "hold", args{}, postkeep.EnqueueOpts{ScheduledAt: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Retry(ctx, j.ID)
		if err == nil || !errors.Is(err, store.ErrConflict) {
			t.Fatalf("err = %v, want ErrConflict", err)
		}
	})

	t.Run("cancelled", func(t *testing.T) {
		j, err := c.Enqueue(ctx, "hold", args{}, postkeep.EnqueueOpts{ScheduledAt: time.Now().Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Cancel(ctx, j.ID); err != nil {
			t.Fatal(err)
		}
		_, err = c.Retry(ctx, j.ID)
		if err == nil || !errors.Is(err, store.ErrConflict) {
			t.Fatalf("err = %v, want ErrConflict", err)
		}
	})
}
