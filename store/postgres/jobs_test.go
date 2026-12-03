package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/postgres"
)

// openPair returns two handles with separate pools on one fresh database,
// standing in for two Postkeep processes.
func openPair(t *testing.T, opts postgres.Options) (*postgres.DB, *postgres.DB) {
	t.Helper()
	a := openFresh(t, opts)
	var name string
	if err := a.Pool().QueryRow(t.Context(), "SELECT current_database()").Scan(&name); err != nil {
		t.Fatal(err)
	}
	b, err := postgres.OpenDB(t.Context(), dsnFor(name), opts)
	if err != nil {
		t.Fatalf("OpenDB second handle: %v", err)
	}
	t.Cleanup(func() { _ = b.Close() })
	return a, b
}

// TestConcurrentClaimers has two handles (separate pools) claim from one
// queue at once. SKIP LOCKED must hand every job to exactly one claimer.
func TestConcurrentClaimers(t *testing.T) {
	tests := []struct {
		name  string
		jobs  int
		batch int
	}{
		{name: "single claims", jobs: 60, batch: 1},
		{name: "batched claims", jobs: 300, batch: 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a, b := openPair(t, postgres.Options{})
			past := time.Now().Add(-time.Minute)
			for i := range tt.jobs {
				if _, err := a.EnqueueJob(t.Context(), store.NewJob{
					Queue: "q", Kind: "k", MaxAttempts: 1, ScheduledAt: past.Add(time.Duration(i) * time.Microsecond),
				}); err != nil {
					t.Fatal(err)
				}
			}
			var (
				mu    sync.Mutex
				owner = map[int64]string{}
				wg    sync.WaitGroup
				errs  = make(chan error, 2)
			)
			start := make(chan struct{})
			for i, s := range []*postgres.DB{a, b} {
				worker := fmt.Sprintf("w%d", i)
				wg.Go(func() {
					<-start
					for {
						js, err := s.ClaimJobs(t.Context(), store.ClaimOpts{Queue: "q", WorkerID: worker, Lease: time.Minute, Limit: tt.batch})
						if err != nil {
							errs <- fmt.Errorf("%s: %w", worker, err)
							return
						}
						if len(js) == 0 {
							return
						}
						mu.Lock()
						for _, j := range js {
							if prev, dup := owner[j.ID]; dup {
								mu.Unlock()
								errs <- fmt.Errorf("job %d claimed by %s and %s", j.ID, prev, worker)
								return
							}
							owner[j.ID] = worker
						}
						mu.Unlock()
					}
				})
			}
			close(start)
			wg.Wait()
			close(errs)
			for err := range errs {
				t.Error(err)
			}
			if len(owner) != tt.jobs {
				t.Fatalf("claimed %d distinct jobs, want %d", len(owner), tt.jobs)
			}
			c, err := a.CountJobs(t.Context(), time.Time{})
			if err != nil {
				t.Fatal(err)
			}
			if c.Running != int64(tt.jobs) || c.Available != 0 {
				t.Fatalf("counts = %+v, want %d running and none available", c, tt.jobs)
			}
		})
	}
}

// waitWoken reports whether Wait returns nil within d.
func waitWoken(t *testing.T, s store.Notifier, d time.Duration) bool {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), d)
	defer cancel()
	err := s.Wait(ctx)
	if err != nil && !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait: %v", err)
	}
	return err == nil
}

// TestNotifyAcrossHandles checks pg_notify delivery between two handles
// with separate pools: delivered on commit, dropped on rollback, and not
// delivered at all with DisableListen.
func TestNotifyAcrossHandles(t *testing.T) {
	errRollback := errors.New("rollback")
	tests := []struct {
		name   string
		opts   postgres.Options
		action func(ctx context.Context, s store.Store) error
		want   bool
	}{
		{
			name:   "notify outside a transaction",
			action: func(ctx context.Context, s store.Store) error { return s.Notify(ctx) },
			want:   true,
		},
		{
			name: "enqueue committed",
			action: func(ctx context.Context, s store.Store) error {
				return s.WithTx(ctx, func(tx store.Store) error {
					_, err := tx.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k"})
					return err
				})
			},
			want: true,
		},
		{
			name: "enqueue rolled back",
			action: func(ctx context.Context, s store.Store) error {
				err := s.WithTx(ctx, func(tx store.Store) error {
					if _, err := tx.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k"}); err != nil {
						return err
					}
					return errRollback
				})
				if errors.Is(err, errRollback) {
					return nil
				}
				return err
			},
			want: false,
		},
		{
			name: "future job does not notify",
			action: func(ctx context.Context, s store.Store) error {
				_, err := s.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k", ScheduledAt: time.Now().Add(time.Hour)})
				return err
			},
			want: false,
		},
		{
			name:   "listen disabled",
			opts:   postgres.Options{DisableListen: true},
			action: func(ctx context.Context, s store.Store) error { return s.Notify(ctx) },
			want:   false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			waiter, sender := openPair(t, tt.opts)
			// Start the listener and let it settle: its connect broadcast
			// must not count as the wake-up under test.
			waitWoken(t, waiter, 500*time.Millisecond)
			woke := make(chan bool, 1)
			go func() { woke <- waitWoken(t, waiter, time.Second) }()
			time.Sleep(100 * time.Millisecond)
			if err := tt.action(t.Context(), sender); err != nil {
				t.Fatalf("action: %v", err)
			}
			if got := <-woke; got != tt.want {
				t.Fatalf("other handle woke = %v, want %v", got, tt.want)
			}
		})
	}
}

// TestNestedWithTxSavepoint checks that a failing nested WithTx undoes only
// its own work when the outer fn handles the error.
func TestNestedWithTxSavepoint(t *testing.T) {
	db := openFresh(t, postgres.Options{})
	errInner := errors.New("inner")
	var outer, inner store.Job
	err := db.WithTx(t.Context(), func(tx store.Store) error {
		var err error
		if outer, err = tx.EnqueueJob(t.Context(), store.NewJob{Queue: "q", Kind: "outer"}); err != nil {
			return err
		}
		ierr := tx.WithTx(t.Context(), func(tx2 store.Store) error {
			if inner, err = tx2.EnqueueJob(t.Context(), store.NewJob{Queue: "q", Kind: "inner"}); err != nil {
				return err
			}
			return errInner
		})
		if !errors.Is(ierr, errInner) {
			return fmt.Errorf("nested WithTx = %v, want errInner", ierr)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("WithTx: %v", err)
	}
	if _, err := db.GetJob(t.Context(), outer.ID); err != nil {
		t.Fatalf("outer job: %v", err)
	}
	if _, err := db.GetJob(t.Context(), inner.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("inner job after savepoint rollback: err = %v, want ErrNotFound", err)
	}
}

// TestWithReadTxRejectsWrites checks that WithReadTx is read-only.
func TestWithReadTxRejectsWrites(t *testing.T) {
	db := openFresh(t, postgres.Options{})
	err := db.WithReadTx(t.Context(), func(tx store.Store) error {
		_, err := tx.EnqueueJob(t.Context(), store.NewJob{Queue: "q", Kind: "k"})
		return err
	})
	if err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("write in WithReadTx: err = %v, want a read-only transaction error", err)
	}
}
