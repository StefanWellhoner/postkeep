package postgres_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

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
// with separate pools, standing in for two processes: delivered on commit
// (including an application transaction bound with BindTx), dropped on
// rollback (including a rolled-back savepoint), not sent for work that is
// due later, and not received at all with DisableListen.
func TestNotifyAcrossHandles(t *testing.T) {
	errRollback := errors.New("rollback")
	futureSetup, futureFail := failCase(func() time.Time { return time.Now().Add(time.Hour) })
	dueSetup, dueFail := failCase(func() time.Time { return time.Now().Add(-time.Second) })
	tests := []struct {
		name   string
		opts   postgres.Options
		setup  func(ctx context.Context, s store.Store) error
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
			name: "enqueue in a rolled-back savepoint",
			action: func(ctx context.Context, s store.Store) error {
				return s.WithTx(ctx, func(tx store.Store) error {
					err := tx.WithTx(ctx, func(sp store.Store) error {
						if _, err := sp.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k"}); err != nil {
							return err
						}
						return errRollback
					})
					if errors.Is(err, errRollback) {
						return nil
					}
					return err
				})
			},
			want: false,
		},
		{
			name:   "fail with a future retry",
			setup:  futureSetup,
			action: futureFail,
			want:   false,
		},
		{
			name:   "fail with a due retry",
			setup:  dueSetup,
			action: dueFail,
			want:   true,
		},
		{
			name: "bound app transaction committed",
			action: func(ctx context.Context, s store.Store) error {
				return inAppTx(ctx, s.(*postgres.DB), true)
			},
			want: true,
		},
		{
			name: "bound app transaction rolled back",
			action: func(ctx context.Context, s store.Store) error {
				return inAppTx(ctx, s.(*postgres.DB), false)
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
			listening := make(chan struct{}, 4)
			defer postgres.SetAfterListen(func() { listening <- struct{}{} })()
			waiter, sender := openPair(t, tt.opts)
			if tt.setup != nil {
				if err := tt.setup(t.Context(), sender); err != nil {
					t.Fatalf("setup: %v", err)
				}
			}
			// The waiter's first Wait starts its listener. The action runs
			// only once LISTEN is in place (the hook), so no notification
			// can slip past; DisableListen has no listener to wait for.
			woke := make(chan bool, 1)
			go func() { woke <- waitWoken(t, waiter, time.Second) }()
			if !tt.opts.DisableListen {
				select {
				case <-listening:
				case <-time.After(10 * time.Second):
					t.Fatal("listener never came up")
				}
			}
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
		if ierr == nil {
			return errors.New("nested WithTx = nil, want errInner")
		}
		if !errors.Is(ierr, errInner) {
			return fmt.Errorf("nested WithTx = %w, want errInner", ierr)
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

// failCase returns a setup that enqueues and claims one job, and an action
// that fails it with a retry at retryAt. Setup runs before the waiter
// watches, so only FailJob's own wake-up (if any) is observed.
func failCase(retryAt func() time.Time) (setup, action func(context.Context, store.Store) error) {
	var id int64
	setup = func(ctx context.Context, s store.Store) error {
		j, err := s.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k", MaxAttempts: 3})
		if err != nil {
			return err
		}
		id = j.ID
		_, err = s.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "w", Lease: time.Minute})
		return err
	}
	action = func(ctx context.Context, s store.Store) error {
		at := retryAt()
		_, err := s.FailJob(ctx, store.FailOpts{JobID: id, WorkerID: "w", Attempt: 1, Error: "boom", RetryAt: &at})
		return err
	}
	return setup, action
}

// inAppTx enqueues one job through BindTx inside a transaction the test
// owns, then commits or rolls it back.
func inAppTx(ctx context.Context, db *postgres.DB, commit bool) error {
	tx, err := db.Pool().Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := db.BindTx(tx).EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "app"}); err != nil {
		return err
	}
	if commit {
		return tx.Commit(ctx)
	}
	return tx.Rollback(ctx)
}

// TestBindTx checks a store bound to an application transaction: its writes
// are visible inside the transaction, appear for others only on commit, are
// gone on rollback, and a bound store used after the transaction ends
// returns the pgx error, wrapped.
func TestBindTx(t *testing.T) {
	tests := []struct {
		name    string
		commit  bool
		wantJob bool
	}{
		{name: "commit", commit: true, wantJob: true},
		{name: "rollback", commit: false, wantJob: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openFresh(t, postgres.Options{})
			ctx := t.Context()
			tx, err := db.Pool().Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(context.Background()) }()
			bound := db.BindTx(tx)
			j, err := bound.EnqueueJob(ctx, store.NewJob{Queue: "app", Kind: "k"})
			if err != nil {
				t.Fatalf("EnqueueJob: %v", err)
			}
			if _, err := bound.GetJob(ctx, j.ID); err != nil {
				t.Fatalf("bound store cannot read its own write: %v", err)
			}
			if _, err := db.GetJob(ctx, j.ID); !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("uncommitted job visible outside the transaction: err = %v", err)
			}
			if tt.commit {
				err = tx.Commit(ctx)
			} else {
				err = tx.Rollback(ctx)
			}
			if err != nil {
				t.Fatal(err)
			}
			_, err = db.GetJob(ctx, j.ID)
			if tt.wantJob {
				if err != nil {
					t.Fatalf("committed job: %v", err)
				}
				js, err := db.ClaimJobs(ctx, store.ClaimOpts{Queue: "app", WorkerID: "w", Lease: time.Minute})
				if err != nil || len(js) != 1 || js[0].ID != j.ID {
					t.Fatalf("claim after commit = %v, %v; want job %d", js, err, j.ID)
				}
			} else if !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("rolled-back job: err = %v, want ErrNotFound", err)
			}
			_, err = bound.EnqueueJob(ctx, store.NewJob{Queue: "app", Kind: "k"})
			if !errors.Is(err, pgx.ErrTxClosed) {
				t.Fatalf("bound store after the transaction ended: err = %v, want wrapped pgx.ErrTxClosed", err)
			}
		})
	}
}

// TestListenErrorReconnect kills the LISTEN connection. OnListenError must
// receive the error, the listener must come back, and notifications must
// flow again.
func TestListenErrorReconnect(t *testing.T) {
	listening := make(chan struct{}, 4)
	defer postgres.SetAfterListen(func() { listening <- struct{}{} })()
	errs := make(chan error, 4)
	opts := postgres.Options{OnListenError: func(err error) { errs <- err }}
	waiter, sender := openPair(t, opts)
	awaitListen := func() {
		t.Helper()
		select {
		case <-listening:
		case <-time.After(10 * time.Second):
			t.Fatal("listener never came up")
		}
	}
	// A short Wait starts the listener.
	wctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	go func() { _ = waiter.Wait(wctx) }()
	awaitListen()
	if _, err := sender.Pool().Exec(t.Context(),
		`SELECT pg_terminate_backend(pid) FROM pg_stat_activity
		 WHERE datname = current_database() AND query LIKE 'LISTEN %'`); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-errs:
		if err == nil {
			t.Fatal("OnListenError got a nil error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("OnListenError was not called after the connection was killed")
	}
	awaitListen()
	woke := make(chan bool, 1)
	go func() { woke <- waitWoken(t, waiter, 2*time.Second) }()
	time.Sleep(50 * time.Millisecond) // let the waiter block; a late start only makes this pass less often, never wrongly
	if err := sender.Notify(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !<-woke {
		t.Fatal("no wake-up after the listener reconnected")
	}
}

// TestRescueExpiredBatches checks that RescueExpired handles more expired
// leases than one batch holds, and stamps them all with the caller's now.
func TestRescueExpiredBatches(t *testing.T) {
	defer postgres.SetRescueBatchSize(2)()
	db := openFresh(t, postgres.Options{})
	ctx := t.Context()
	for range 5 {
		if _, err := db.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k", MaxAttempts: 2}); err != nil {
			t.Fatal(err)
		}
	}
	if js, err := db.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "w", Lease: time.Second, Limit: 5}); err != nil || len(js) != 5 {
		t.Fatalf("claim = %d jobs, %v", len(js), err)
	}
	at := time.Now().Add(time.Hour).UTC().Truncate(time.Microsecond)
	n, err := db.RescueExpired(ctx, at)
	if err != nil {
		t.Fatal(err)
	}
	if n != 5 {
		t.Fatalf("rescued %d, want 5", n)
	}
	js, err := db.ListJobs(ctx, store.ListJobsOpts{Queue: "q"})
	if err != nil {
		t.Fatal(err)
	}
	for _, j := range js {
		if j.State != store.JobStatePending || !j.ScheduledAt.Equal(at) || !j.UpdatedAt.Equal(at) {
			t.Errorf("job %d = %s scheduled %v updated %v, want pending at %v", j.ID, j.State, j.ScheduledAt, j.UpdatedAt, at)
		}
	}
}

// TestClaimJobsNeverOverClaims has several claimers, each asking for one job,
// race for a queue that holds more jobs than there are claimers, many times
// over. Every claimer must get at most its limit and no job may go to two
// claimers. The claim is one UPDATE over a SKIP LOCKED subquery; a plan that
// re-runs that subquery per candidate row can hand one claimer extra rows,
// which delivers a job twice (PK-106). The over-claim is rare, so the test
// repeats the race instead of relying on one run.
func TestClaimJobsNeverOverClaims(t *testing.T) {
	tests := []struct {
		name       string
		claimers   int
		jobs       int
		limit      int
		iterations int
	}{
		{name: "limit 1 with spare jobs", claimers: 8, jobs: 16, limit: 1, iterations: 60},
		{name: "limit 1 with fewer jobs than claimers", claimers: 8, jobs: 5, limit: 1, iterations: 60},
		{name: "limit 3", claimers: 6, jobs: 12, limit: 3, iterations: 30},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openFresh(t, postgres.Options{MaxConns: int32(tt.claimers)})
			ctx := t.Context()
			// The first enqueue creates the queue row; the rest of each
			// round is bulk-inserted to keep the test quick.
			if _, err := db.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k", MaxAttempts: 1, ScheduledAt: time.Now().Add(-time.Hour)}); err != nil {
				t.Fatal(err)
			}
			for it := range tt.iterations {
				if _, err := db.Pool().Exec(ctx, `DELETE FROM postkeep.jobs`); err != nil {
					t.Fatal(err)
				}
				if _, err := db.Pool().Exec(ctx, `INSERT INTO postkeep.jobs
					(queue, kind, args, state, attempt, max_attempts, original_max_attempts, scheduled_at, created_at, updated_at)
					SELECT 'q', 'k', '{}', 'pending', 0, 1, 1, now() - interval '1 hour' + n * interval '1 millisecond', now(), now()
					FROM generate_series(1, $1) AS n`, tt.jobs); err != nil {
					t.Fatal(err)
				}
				var (
					mu    sync.Mutex
					owner = map[int64]int{}
					wg    sync.WaitGroup
					start = make(chan struct{})
				)
				for c := range tt.claimers {
					wg.Go(func() {
						<-start
						js, err := db.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: fmt.Sprintf("w%d", c), Lease: time.Minute, Limit: tt.limit})
						if err != nil {
							t.Errorf("iteration %d: claimer %d: %v", it, c, err)
							return
						}
						if len(js) > tt.limit {
							t.Errorf("iteration %d: claimer %d got %d jobs (%v), limit is %d", it, c, len(js), jobIDs(js), tt.limit)
						}
						mu.Lock()
						defer mu.Unlock()
						for _, j := range js {
							if prev, dup := owner[j.ID]; dup {
								t.Errorf("iteration %d: job %d claimed by claimers %d and %d", it, j.ID, prev, c)
							}
							owner[j.ID] = c
						}
					})
				}
				close(start)
				wg.Wait()
				if t.Failed() {
					return
				}
			}
		})
	}
}

func jobIDs(js []store.Job) []int64 {
	ids := make([]int64, len(js))
	for i, j := range js {
		ids[i] = j.ID
	}
	return ids
}

// TestClaimJobsHonoursLimitUnderNestedLoopPlan pins the plan that over-claimed
// (PK-106). Written as WHERE id IN (SELECT ... LIMIT n FOR UPDATE SKIP LOCKED),
// the claim can be planned as a nested-loop semi join that re-runs the
// subquery for every row of the outer scan. Within one statement the rows it
// already updated are no longer pending, so each re-run picks the next job
// and the UPDATE claims far more than n. Which plan the planner picks depends
// on table statistics, which is why the concurrent test above hit it only
// now and then. Here the connection's planner settings take away the
// alternatives, so the old query over-claims every time on every supported
// Postgres major, while the current one must still return exactly the limit.
func TestClaimJobsHonoursLimitUnderNestedLoopPlan(t *testing.T) {
	requirePG(t)
	u, err := url.Parse(dsnFor(createDB(t, pg.template)))
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("options", "-c enable_hashagg=off -c enable_hashjoin=off -c enable_mergejoin=off -c enable_material=off -c enable_sort=off -c enable_seqscan=off")
	// pgx reads a "+" in the query as a literal plus, not a space.
	u.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20")
	db, err := postgres.OpenDB(t.Context(), u.String(), postgres.Options{})
	if err != nil {
		t.Fatalf("OpenDB: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	ctx := t.Context()
	past := time.Now().Add(-time.Hour)
	for i := range 6 {
		if _, err := db.EnqueueJob(ctx, store.NewJob{Queue: "q", Kind: "k", MaxAttempts: 1, ScheduledAt: past.Add(time.Duration(i) * time.Millisecond)}); err != nil {
			t.Fatal(err)
		}
	}
	for _, limit := range []int{1, 2} {
		js, err := db.ClaimJobs(ctx, store.ClaimOpts{Queue: "q", WorkerID: "w", Lease: time.Minute, Limit: limit})
		if err != nil {
			t.Fatal(err)
		}
		if len(js) != limit {
			t.Fatalf("ClaimJobs(limit %d) returned %d jobs %v, want exactly %d", limit, len(js), jobIDs(js), limit)
		}
	}
	c, err := db.CountJobs(ctx, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if c.Running != 3 || c.Available != 3 {
		t.Fatalf("counts = %+v, want 3 running and 3 available", c)
	}
}
