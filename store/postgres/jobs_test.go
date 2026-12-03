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

// failedEventJob creates an old event with one failed job and returns both.
func failedEventJob(t *testing.T, s store.Store, created time.Time) (store.Event, store.Job) {
	t.Helper()
	e, err := s.InsertEvent(t.Context(), store.NewEvent{Source: "test", Endpoint: "e", CreatedAt: created})
	if err != nil {
		t.Fatal(err)
	}
	j, err := s.EnqueueJob(t.Context(), store.NewJob{Queue: "q", Kind: "k", EventID: &e.ID, MaxAttempts: 1})
	if err != nil {
		t.Fatal(err)
	}
	js, err := s.ClaimJobs(t.Context(), store.ClaimOpts{Queue: "q", WorkerID: "w", Lease: time.Minute})
	if err != nil || len(js) != 1 || js[0].ID != j.ID {
		t.Fatalf("claim = %v, %v; want job %d", js, err, j.ID)
	}
	if _, err := s.FailJob(t.Context(), store.FailOpts{JobID: j.ID, WorkerID: "w", Attempt: 1, Error: "boom"}); err != nil {
		t.Fatal(err)
	}
	return e, j
}

// TestPurgeRechecksAfterLock makes a job pending between the purge's lock
// and delete statements. The delete runs on a fresh snapshot and must keep
// the event.
func TestPurgeRechecksAfterLock(t *testing.T) {
	db := openFresh(t, postgres.Options{})
	old := time.Now().Add(-48 * time.Hour)
	kept, keptJob := failedEventJob(t, db, old)
	gone, _ := failedEventJob(t, db, old.Add(time.Second))

	hooked := false
	defer postgres.SetAfterPurgeLock(func(ids []int64) {
		if hooked {
			return
		}
		hooked = true
		// Another connection commits the change while the purge holds its
		// event locks. Updating jobs.state needs no lock on the event row.
		if _, err := db.Pool().Exec(context.Background(),
			"UPDATE postkeep.jobs SET state = 'pending' WHERE id = $1", keptJob.ID); err != nil {
			t.Errorf("make job pending: %v", err)
		}
	})()

	n, err := db.PurgeOlderThan(t.Context(), time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if !hooked {
		t.Fatal("purge never reached the lock hook")
	}
	if n != 1 {
		t.Fatalf("purged %d, want 1", n)
	}
	if _, err := db.GetEvent(t.Context(), kept.ID); err != nil {
		t.Fatalf("event with a now-pending job was purged: %v", err)
	}
	if _, err := db.GetEvent(t.Context(), gone.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("event with only a failed job: err = %v, want ErrNotFound", err)
	}
}

// TestManualRetryAgainstPurge races manual retries with purges. Whatever
// the interleaving, a retry that succeeded must leave its job pending (the
// purge never deletes it afterwards), and a retry that lost to the purge
// must report ErrNotFound with the job gone.
func TestManualRetryAgainstPurge(t *testing.T) {
	tests := []struct {
		name   string
		events int
		batch  int
	}{
		{name: "one batch", events: 30, batch: 500},
		{name: "small batches", events: 30, batch: 4},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			defer postgres.SetPurgeBatchSize(tt.batch)()
			a, b := openPair(t, postgres.Options{})
			old := time.Now().Add(-48 * time.Hour)
			jobs := make([]store.Job, 0, tt.events)
			for i := range tt.events {
				_, j := failedEventJob(t, a, old.Add(time.Duration(i)*time.Millisecond))
				jobs = append(jobs, j)
			}
			retried := make([]error, len(jobs))
			var wg sync.WaitGroup
			start := make(chan struct{})
			for i, j := range jobs {
				wg.Go(func() {
					<-start
					_, retried[i] = a.ManualRetryJob(t.Context(), j.ID)
				})
			}
			purgeErrs := make([]error, 2)
			for i, s := range []*postgres.DB{a, b} {
				wg.Go(func() {
					<-start
					_, purgeErrs[i] = s.PurgeOlderThan(t.Context(), time.Now().Add(-time.Hour))
				})
			}
			close(start)
			wg.Wait()
			for i, err := range purgeErrs {
				if err != nil {
					t.Fatalf("purge %d: %v", i, err)
				}
			}
			for i, j := range jobs {
				got, gerr := a.GetJob(t.Context(), j.ID)
				switch err := retried[i]; {
				case err == nil:
					if gerr != nil {
						t.Errorf("job %d: retry succeeded but the job is gone: %v", j.ID, gerr)
					} else if got.State != store.JobStatePending {
						t.Errorf("job %d: retry succeeded but state is %s", j.ID, got.State)
					}
				case errors.Is(err, store.ErrNotFound):
					if !errors.Is(gerr, store.ErrNotFound) {
						t.Errorf("job %d: retry got ErrNotFound but GetJob = %v", j.ID, gerr)
					}
				default:
					t.Errorf("job %d: retry: %v", j.ID, err)
				}
			}
		})
	}
}
