package postkeep_test

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// chanSource is a fake push-style input (think HTTP): it commits each body
// from a channel via source.Deliver and records acks.
type chanSource struct {
	name  string
	in    chan []byte
	mu    sync.Mutex
	acked []int64
	done  chan struct{}
}

func (s *chanSource) Name() string { return s.name }

func (s *chanSource) Run(ctx context.Context, in source.Ingester) error {
	defer close(s.done)
	for {
		select {
		case <-ctx.Done():
			return nil
		case b := <-s.in:
			_, err := source.Deliver(ctx, in, store.NewEvent{Source: s.name, Endpoint: "orders", Body: b},
				func(_ context.Context, ev store.Event) error {
					s.mu.Lock()
					s.acked = append(s.acked, ev.ID)
					s.mu.Unlock()
					return nil
				})
			if err != nil {
				return err
			}
		}
	}
}

// batchSource is a second, differently shaped fake input (think broker): it
// commits a fixed batch through Ingest directly, then idles until cancelled.
type batchSource struct {
	name   string
	bodies []string
	acked  atomic.Int64
	done   chan struct{}
}

func (s *batchSource) Name() string { return s.name }

func (s *batchSource) Run(ctx context.Context, in source.Ingester) error {
	defer close(s.done)
	for _, b := range s.bodies {
		if _, _, err := in.Ingest(ctx, store.NewEvent{Source: s.name, Body: []byte(b)}); err != nil {
			return err // not committed: do not ack
		}
		s.acked.Add(1)
	}
	<-ctx.Done()
	return nil
}

func TestRegisteredSourcesShareIngestPath(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{DisableRetention: true})

	var mu sync.Mutex
	handled := map[string]int{}
	if err := postkeep.Register(c, "handle", func(ctx context.Context, a postkeep.EventArgs) error {
		ev, err := c.Store().GetEvent(ctx, a.EventID)
		if err != nil {
			return err
		}
		mu.Lock()
		handled[ev.Source]++
		mu.Unlock()
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for _, src := range []string{"hook", "bus"} {
		if err := c.AddRule(postkeep.Rule{Source: src, Kind: "handle"}); err != nil {
			t.Fatal(err)
		}
	}

	hook := &chanSource{name: "hook", in: make(chan []byte), done: make(chan struct{})}
	bus := &batchSource{name: "bus", bodies: []string{"a", "b", "c"}, done: make(chan struct{})}
	for _, s := range []source.Source{hook, bus} {
		if err := c.RegisterSource(s); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	hook.in <- []byte("x")
	hook.in <- []byte("y")

	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		h, b := handled["hook"], handled["bus"]
		mu.Unlock()
		if h == 2 && b == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("handled hook=%d bus=%d, want 2 and 3", h, b)
		}
		time.Sleep(10 * time.Millisecond)
	}

	if err := c.Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	for _, d := range []chan struct{}{hook.done, bus.done} {
		select {
		case <-d:
		default:
			t.Fatal("Stop returned before a Source's Run returned")
		}
	}
	hook.mu.Lock()
	defer hook.mu.Unlock()
	if len(hook.acked) != 2 || bus.acked.Load() != 3 {
		t.Fatalf("acked hook=%d bus=%d", len(hook.acked), bus.acked.Load())
	}
	for _, id := range hook.acked {
		ev, err := db.GetEvent(context.Background(), id)
		if err != nil || ev.Source != "hook" || ev.Endpoint != "orders" {
			t.Fatalf("acked event %d not committed as expected: %+v %v", id, ev, err)
		}
	}
}

type nopSource struct{ name string }

func (s nopSource) Name() string                                     { return s.name }
func (s nopSource) Run(ctx context.Context, _ source.Ingester) error { <-ctx.Done(); return nil }

func TestRegisterSourceErrors(t *testing.T) {
	c := newClient(t, openDB(t), postkeep.Options{DisableRetention: true})
	if err := c.RegisterSource(nil); !errors.Is(err, postkeep.ErrNilSource) {
		t.Fatalf("nil: %v", err)
	}
	if err := c.RegisterSource(nopSource{}); err == nil {
		t.Fatal("empty name accepted")
	}
	if err := c.RegisterSource(nopSource{"a"}); err != nil {
		t.Fatal(err)
	}
	if err := c.RegisterSource(nopSource{"a"}); !errors.Is(err, postkeep.ErrDuplicateSource) {
		t.Fatalf("dup: %v", err)
	}
	start(t, c)
	if err := c.RegisterSource(nopSource{"b"}); !errors.Is(err, postkeep.ErrStarted) {
		t.Fatalf("after start: %v", err)
	}
}

// A Source whose Run fails is logged and does not stop the Client.
func TestSourceRunErrorDoesNotStopClient(t *testing.T) {
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{DisableRetention: true})
	failed := &failSource{done: make(chan struct{})}
	ok := &batchSource{name: "ok", bodies: []string{"z"}, done: make(chan struct{})}
	_ = c.RegisterSource(failed)
	_ = c.RegisterSource(ok)
	start(t, c)
	<-failed.done
	deadline := time.Now().Add(5 * time.Second)
	for ok.acked.Load() != 1 {
		if time.Now().After(deadline) {
			t.Fatal("ok source did not commit")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, _, err := c.Ingest(context.Background(), store.NewEvent{Source: "direct"}); err != nil {
		t.Fatal(err)
	}
}

type failSource struct{ done chan struct{} }

func (s *failSource) Name() string { return "fail" }
func (s *failSource) Run(context.Context, source.Ingester) error {
	close(s.done)
	return errors.New("boom")
}
