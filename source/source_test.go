package source_test

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"testing"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

// *postkeep.Client is the Ingester Sources are expected to use.
var _ source.Ingester = (*postkeep.Client)(nil)

// delivery is one message from a fake sender.
type delivery struct {
	id   string
	body []byte
}

// fakeSource reads deliveries from a channel and records which ones it acked
// and which it nacked (asked the sender to retry).
type fakeSource struct {
	in chan delivery

	mu     sync.Mutex
	acked  []string
	nacked []string
	events []store.Event
}

var _ source.Source = (*fakeSource)(nil)

func (f *fakeSource) Name() string { return "fake" }

func (f *fakeSource) Run(ctx context.Context, in source.Ingester) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case d, ok := <-f.in:
			if !ok {
				return nil
			}
			_, err := source.Deliver(ctx, in, store.NewEvent{
				Source: f.Name(), Endpoint: "test", Body: d.body, DedupeKey: d.id,
			}, func(_ context.Context, ev store.Event) error {
				f.mu.Lock()
				defer f.mu.Unlock()
				f.acked = append(f.acked, d.id)
				f.events = append(f.events, ev)
				return nil
			})
			if err != nil {
				f.mu.Lock()
				f.nacked = append(f.nacked, d.id)
				f.mu.Unlock()
			}
		}
	}
}

func runFake(t *testing.T, in source.Ingester, ds ...delivery) *fakeSource {
	t.Helper()
	f := &fakeSource{in: make(chan delivery, len(ds))}
	for _, d := range ds {
		f.in <- d
	}
	close(f.in)
	if err := f.Run(context.Background(), in); err != nil {
		t.Fatalf("Run: %v", err)
	}
	return f
}

// fakeIngester records the order of commits and can be told to fail.
type fakeIngester struct {
	fail    error
	commits int
	log     *[]string
}

func (f *fakeIngester) Ingest(_ context.Context, e store.NewEvent) (store.Event, []store.Job, error) {
	*f.log = append(*f.log, "ingest:"+e.DedupeKey)
	if f.fail != nil {
		return store.Event{}, nil, f.fail
	}
	f.commits++
	return store.Event{ID: int64(f.commits), Source: e.Source, DedupeKey: e.DedupeKey}, nil, nil
}

func TestDeliverAcksAfterCommit(t *testing.T) {
	var log []string
	in := &fakeIngester{log: &log}
	ev, err := source.Deliver(context.Background(), in, store.NewEvent{Source: "s", DedupeKey: "d1"},
		func(_ context.Context, ev store.Event) error {
			log = append(log, "ack:"+ev.DedupeKey)
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	if ev.ID != 1 {
		t.Fatalf("event ID = %d, want 1", ev.ID)
	}
	if len(log) != 2 || log[0] != "ingest:d1" || log[1] != "ack:d1" {
		t.Fatalf("order = %v, want [ingest:d1 ack:d1]", log)
	}
}

func TestDeliverCommitFailureNeverAcks(t *testing.T) {
	boom := errors.New("disk full")
	var log []string
	in := &fakeIngester{fail: boom, log: &log}
	acked := false
	_, err := source.Deliver(context.Background(), in, store.NewEvent{Source: "s", DedupeKey: "d1"},
		func(context.Context, store.Event) error { acked = true; return nil })
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v, want %v", err, boom)
	}
	if acked {
		t.Fatal("acked after failed commit")
	}
}

func TestDeliverAckErrorReturned(t *testing.T) {
	var log []string
	in := &fakeIngester{log: &log}
	ackErr := errors.New("connection reset")
	ev, err := source.Deliver(context.Background(), in, store.NewEvent{Source: "s"},
		func(context.Context, store.Event) error { return ackErr })
	if !errors.Is(err, ackErr) {
		t.Fatalf("err = %v, want %v", err, ackErr)
	}
	if ev.ID == 0 || in.commits != 1 {
		t.Fatal("event should already be committed when ack fails")
	}
}

func TestDeliverNilIngester(t *testing.T) {
	_, err := source.Deliver(context.Background(), nil, store.NewEvent{}, func(context.Context, store.Event) error {
		t.Fatal("ack called")
		return nil
	})
	if !errors.Is(err, source.ErrNilIngester) {
		t.Fatalf("err = %v", err)
	}
}

func TestFakeSourceFailureNacks(t *testing.T) {
	var log []string
	f := runFake(t, &fakeIngester{fail: errors.New("commit failed"), log: &log},
		delivery{id: "a"}, delivery{id: "b"})
	if len(f.acked) != 0 {
		t.Fatalf("acked = %v, want none", f.acked)
	}
	if len(f.nacked) != 2 {
		t.Fatalf("nacked = %v, want [a b]", f.nacked)
	}
}

func openClient(t *testing.T) (*postkeep.Client, *sqlite.DB) {
	t.Helper()
	db, err := sqlite.OpenDB(context.Background(), filepath.Join(t.TempDir(), "pk.db"), sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	c, err := postkeep.New(db, postkeep.Options{DisableRetention: true})
	if err != nil {
		t.Fatal(err)
	}
	return c, db
}

// With a real Client, every acked delivery is readable from the store.
func TestFakeSourceWithClientAcksCommitted(t *testing.T) {
	c, db := openClient(t)
	f := runFake(t, c, delivery{id: "a", body: []byte(`{"n":1}`)}, delivery{id: "b", body: []byte(`{"n":2}`)})
	if len(f.acked) != 2 || len(f.nacked) != 0 {
		t.Fatalf("acked = %v nacked = %v", f.acked, f.nacked)
	}
	for _, ev := range f.events {
		got, err := db.GetEvent(context.Background(), ev.ID)
		if err != nil {
			t.Fatalf("acked event %d not in store: %v", ev.ID, err)
		}
		if got.Source != "fake" || got.DedupeKey != ev.DedupeKey {
			t.Fatalf("stored = %+v", got)
		}
	}
}

// With a real Client whose store cannot commit, nothing is acked.
func TestFakeSourceWithClientCommitFailureNeverAcks(t *testing.T) {
	c, db := openClient(t)
	_ = db.Close() // every commit now fails
	f := runFake(t, c, delivery{id: "a"})
	if len(f.acked) != 0 || len(f.nacked) != 1 {
		t.Fatalf("acked = %v nacked = %v", f.acked, f.nacked)
	}
}
