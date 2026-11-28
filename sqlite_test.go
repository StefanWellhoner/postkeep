package postkeep_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/retention"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

func newSQLite(t *testing.T, opts ...postkeep.SQLiteOption) *postkeep.SQLite {
	t.Helper()
	db, err := postkeep.NewSQLite(context.Background(), filepath.Join(t.TempDir(), "pk.db"), opts...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func TestNewSQLiteOpensAndMigrates(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "pk.db")

	db, err := postkeep.NewSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("database file not created: %v", err)
	}
	ev, err := db.InsertEvent(ctx, store.NewEvent{Source: "manual", Body: []byte(`{}`)})
	if err != nil {
		t.Fatalf("insert after open (migrations applied?): %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopening an existing file keeps its data and re-running migrations is a no-op.
	again, err := postkeep.NewSQLite(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	got, err := again.GetEvent(ctx, ev.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Source != "manual" {
		t.Fatalf("reopened event source = %q", got.Source)
	}
}

func TestNewSQLiteRejectsBadPaths(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "plain-file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		path    string
		wantMsg string
	}{
		{name: "empty", path: "", wantMsg: "file path is required"},
		{name: "memory", path: ":memory:", wantMsg: "file path is required"},
		{name: "memory mode", path: "file:pk?mode=memory", wantMsg: "file path is required"},
		{name: "query string", path: filepath.Join(dir, "pk.db?cache=shared"), wantMsg: "must not contain '?'"},
		{name: "parent is a file", path: filepath.Join(file, "pk.db")},
		{name: "missing parent directory", path: filepath.Join(dir, "no", "such", "dir", "pk.db")},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db, err := postkeep.NewSQLite(context.Background(), tc.path)
			if err == nil {
				_ = db.Close()
				t.Fatalf("NewSQLite(%q) succeeded, want error", tc.path)
			}
			if db != nil {
				t.Fatalf("NewSQLite(%q) returned a handle with an error", tc.path)
			}
			if tc.wantMsg != "" && !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.wantMsg)
			}
		})
	}
}

func TestNewSQLiteHonoursCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	db, err := postkeep.NewSQLite(ctx, filepath.Join(t.TempDir(), "pk.db"))
	if err == nil {
		_ = db.Close()
		t.Fatal("NewSQLite with a cancelled context succeeded, want error")
	}
}

func TestNewSQLiteOptionsTakeEffect(t *testing.T) {
	big := strings.Repeat("x", 4096)
	tests := []struct {
		name    string
		opts    []postkeep.SQLiteOption
		event   store.NewEvent
		wantErr error
	}{
		{
			name:  "default caps accept a normal event",
			event: store.NewEvent{Source: "t", Body: []byte(big), Headers: map[string]string{"a": "b"}},
		},
		{
			name:    "body cap rejects a larger body",
			opts:    []postkeep.SQLiteOption{postkeep.WithSQLiteMaxBodyBytes(1024)},
			event:   store.NewEvent{Source: "t", Body: []byte(big)},
			wantErr: store.ErrBodyTooLarge,
		},
		{
			name:  "body cap accepts a body within it",
			opts:  []postkeep.SQLiteOption{postkeep.WithSQLiteMaxBodyBytes(8192)},
			event: store.NewEvent{Source: "t", Body: []byte(big)},
		},
		{
			name:    "header cap rejects larger headers",
			opts:    []postkeep.SQLiteOption{postkeep.WithSQLiteMaxHeaderBytes(64)},
			event:   store.NewEvent{Source: "t", Headers: map[string]string{"x-big": big}},
			wantErr: store.ErrHeadersTooLarge,
		},
		{
			name:  "negative body cap disables it",
			opts:  []postkeep.SQLiteOption{postkeep.WithSQLiteMaxBodyBytes(-1)},
			event: store.NewEvent{Source: "t", Body: []byte(strings.Repeat("y", 2<<20))},
		},
		{
			name: "busy timeout and read conns are accepted",
			opts: []postkeep.SQLiteOption{
				postkeep.WithSQLiteBusyTimeout(250 * time.Millisecond),
				postkeep.WithSQLiteReadConns(2),
			},
			event: store.NewEvent{Source: "t", Body: []byte("ok")},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			db := newSQLite(t, tc.opts...)
			_, err := db.InsertEvent(context.Background(), tc.event)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("InsertEvent error = %v, want %v", err, tc.wantErr)
			}
		})
	}
}

func TestSQLiteClose(t *testing.T) {
	ctx := context.Background()
	db, err := postkeep.NewSQLite(ctx, filepath.Join(t.TempDir(), "pk.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if _, err := db.InsertEvent(ctx, store.NewEvent{Source: "t"}); err == nil {
		t.Fatal("InsertEvent after Close succeeded, want error")
	}
	if _, err := db.CountEvents(ctx, time.Time{}); err == nil {
		t.Fatal("CountEvents after Close succeeded, want error")
	}
	if err := db.IncrementalVacuum(ctx, 0); err == nil {
		t.Fatal("IncrementalVacuum after Close succeeded, want error")
	}
}

func TestSQLiteIncrementalVacuum(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "pk.db")
	db, err := postkeep.NewSQLite(ctx, path, postkeep.WithSQLiteMaxBodyBytes(-1))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	body := []byte(strings.Repeat("z", 256<<10))
	for range 8 {
		if _, err := db.InsertEvent(ctx, store.NewEvent{Source: "t", Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.PurgeOlderThan(ctx, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	for _, pages := range []int{0, 5, -1} {
		if err := db.IncrementalVacuum(ctx, pages); err != nil {
			t.Fatalf("IncrementalVacuum(%d): %v", pages, err)
		}
	}
	if n, err := db.CountEvents(ctx, time.Time{}); err != nil || n != 0 {
		t.Fatalf("CountEvents = %d, %v; want 0, nil", n, err)
	}
}

// The retention loop vacuums stores that implement retention.Vacuumer, so the
// handle must satisfy it.
var _ retention.Vacuumer = (*postkeep.SQLite)(nil)

func TestSQLiteWorksWithClient(t *testing.T) {
	ctx := context.Background()
	db := newSQLite(t)

	client, err := postkeep.New(db, postkeep.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if client.Store() == nil {
		t.Fatal("Client.Store() is nil")
	}

	done := make(chan struct{})
	if err := postkeep.Register(client, "greet", func(ctx context.Context, a struct{ Name string }) error {
		close(done)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := client.Start(ctx); err != nil {
		t.Fatal(err)
	}
	job, err := client.Enqueue(ctx, "greet", struct{ Name string }{"x"}, postkeep.EnqueueOpts{})
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("worker did not run")
	}
	if err := client.Stop(ctx); err != nil {
		t.Fatal(err)
	}

	got, err := db.GetJob(ctx, job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "completed" {
		t.Fatalf("job state = %q, want completed", got.State)
	}
	// Stop does not close the store: the caller still owns it.
	if _, err := db.CountEvents(ctx, time.Time{}); err != nil {
		t.Fatalf("store unusable after Stop: %v", err)
	}
}
