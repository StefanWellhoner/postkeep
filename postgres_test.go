package postkeep_test

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// Compile-time check that the handle can be passed to New. It lives in a
// test so that converting *Postgres to an interface in the library itself
// cannot pull the driver into SQLite-only programs.
var _ store.Store = (*postkeep.Postgres)(nil)

// pgDSN returns a DSN for a new, empty database that is dropped when t
// ends, using the same environment as store/postgres's tests. Without
// POSTKEEP_TEST_POSTGRES_URL it skips, unless POSTKEEP_REQUIRE_POSTGRES=1.
func pgDSN(t *testing.T) string {
	t.Helper()
	raw := os.Getenv("POSTKEEP_TEST_POSTGRES_URL")
	if raw == "" {
		if os.Getenv("POSTKEEP_REQUIRE_POSTGRES") == "1" {
			t.Fatal("POSTKEEP_TEST_POSTGRES_URL is not set but POSTKEEP_REQUIRE_POSTGRES=1")
		}
		t.Skip("set POSTKEEP_TEST_POSTGRES_URL to run Postgres tests")
	}
	u, err := url.Parse(raw)
	if err != nil {
		t.Fatal("POSTKEEP_TEST_POSTGRES_URL is not a URL") // never echo it: it may hold a password
	}
	admin, err := pgx.Connect(t.Context(), raw)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	name := pgx.Identifier{fmt.Sprintf("pk_root_%d_%d", os.Getpid(), time.Now().UnixNano())}.Sanitize()
	if _, err := admin.Exec(t.Context(), "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if _, err := admin.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Errorf("drop test database: %v", err)
		}
		_ = admin.Close(ctx)
	})
	u.Path = "/" + name[1:len(name)-1]
	return u.String()
}

func openPostgres(t *testing.T, dsn string, opts ...postkeep.PostgresOption) *postkeep.Postgres {
	t.Helper()
	db, err := postkeep.NewPostgres(t.Context(), dsn, opts...)
	if err != nil {
		t.Fatalf("NewPostgres: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

// TestEnqueueTx runs a worker Client and, standing in for another process,
// a producer Client on its own handle. The worker polls only once an hour,
// so a job it picks up within seconds was delivered by the commit's
// wake-up. A committed job appears and is handled; a rolled-back one never
// exists and wakes nobody.
func TestEnqueueTx(t *testing.T) {
	dsn := pgDSN(t)
	workerDB := openPostgres(t, dsn)
	producerDB := openPostgres(t, dsn, postkeep.WithPostgresMaxConns(2))

	ran := make(chan string, 16)
	worker := newClient(t, workerDB, postkeep.Options{PollInterval: time.Hour})
	if err := postkeep.Register(worker, "order.created", func(_ context.Context, args struct{ Order string }) error {
		ran <- args.Order
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := worker.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = worker.Stop(context.Background()) })
	producer, err := postkeep.New(producerDB, postkeep.Options{})
	if err != nil {
		t.Fatal(err)
	}

	pool := producerPool(t, dsn)
	enqueue := func(order string, commit bool) (store.Job, error) {
		tx, err := pool.Begin(t.Context())
		if err != nil {
			return store.Job{}, err
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		if _, err := tx.Exec(t.Context(), "SELECT 1"); err != nil { // stand-in for the app's own write
			return store.Job{}, err
		}
		j, err := producer.EnqueueTx(t.Context(), tx, "order.created", struct{ Order string }{order}, postkeep.EnqueueOpts{})
		if err != nil {
			return store.Job{}, err
		}
		if commit {
			return j, tx.Commit(t.Context())
		}
		return j, tx.Rollback(t.Context())
	}

	// Warm up: the worker's LISTEN connection starts with its first Wait.
	// Keep committing warm-up jobs until one is handled, which proves the
	// wake-up path is live, then wait for every warm-up job we committed
	// so none can arrive during the rollback subtest.
	deadline := time.After(20 * time.Second)
	warmSent, warmGot := 0, 0
warm:
	for {
		if _, err := enqueue("warm-up", true); err != nil {
			t.Fatal(err)
		}
		warmSent++
		select {
		case <-ran:
			warmGot++
			break warm
		case <-time.After(200 * time.Millisecond):
		case <-deadline:
			t.Fatal("worker never woke for a committed job")
		}
	}
	for warmGot < warmSent {
		select {
		case <-ran:
			warmGot++
		case <-deadline:
			t.Fatalf("only %d of %d warm-up jobs completed before deadline", warmGot, warmSent)
		}
	}

	tests := []struct {
		name    string
		commit  bool
		wantRun bool
	}{
		{name: "rollback", commit: false, wantRun: false},
		{name: "commit", commit: true, wantRun: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			j, err := enqueue(tt.name, tt.commit)
			if err != nil {
				t.Fatalf("EnqueueTx: %v", err)
			}
			wait := 2 * time.Second
			if tt.wantRun {
				wait = 10 * time.Second
			}
			select {
			case got := <-ran:
				if !tt.wantRun || got != tt.name {
					t.Fatalf("worker ran %q, want run = %v", got, tt.wantRun)
				}
			case <-time.After(wait):
				if tt.wantRun {
					t.Fatal("worker did not wake for the committed job")
				}
			}
			_, err = workerDB.GetJob(t.Context(), j.ID)
			if tt.commit && err != nil {
				t.Fatalf("committed job: %v", err)
			}
			if !tt.commit && !errors.Is(err, store.ErrNotFound) {
				t.Fatalf("rolled-back job: err = %v, want ErrNotFound", err)
			}
		})
	}
}

// producerPool is the "application's" pool for TestEnqueueTx, separate from
// both Postkeep handles.
func producerPool(t *testing.T, dsn string) interface {
	Begin(context.Context) (pgx.Tx, error)
} {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(context.Background()) })
	return conn
}

func TestEnqueueTxUnsupported(t *testing.T) {
	db, err := postkeep.NewSQLite(t.Context(), filepath.Join(t.TempDir(), "pk.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	c, err := postkeep.New(db, postkeep.Options{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.EnqueueTx(t.Context(), nil, "k", nil, postkeep.EnqueueOpts{})
	if !errors.Is(err, postkeep.ErrTxUnsupported) {
		t.Fatalf("EnqueueTx on SQLite: err = %v, want ErrTxUnsupported", err)
	}
}

// TestNewPostgresOptions checks the option plumbing: a shared pool is left
// open by Close, and DSN plus pool together is rejected.
func TestNewPostgresOptions(t *testing.T) {
	dsn := pgDSN(t)
	pool := sharedPool(t, dsn)
	tests := []struct {
		name    string
		dsn     string
		opts    []postkeep.PostgresOption
		wantErr bool
	}{
		{name: "own pool", dsn: dsn, opts: []postkeep.PostgresOption{postkeep.WithPostgresMaxConns(2), postkeep.WithPostgresListen(false)}},
		{name: "shared pool", opts: []postkeep.PostgresOption{postkeep.WithPostgresPool(pool)}},
		{name: "dsn and pool", dsn: dsn, opts: []postkeep.PostgresOption{postkeep.WithPostgresPool(pool)}, wantErr: true},
		{name: "neither", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, err := postkeep.NewPostgres(t.Context(), tt.dsn, tt.opts...)
			if tt.wantErr {
				if err == nil {
					_ = db.Close()
					t.Fatal("NewPostgres succeeded, want an error")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err := db.EnqueueJob(t.Context(), store.NewJob{Queue: "q", Kind: "k"}); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			if err := pool.Ping(t.Context()); err != nil {
				t.Fatalf("shared pool closed by Close: %v", err)
			}
		})
	}
}

func sharedPool(t *testing.T, dsn string) *pgxpool.Pool {
	t.Helper()
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool
}
