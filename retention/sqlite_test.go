package retention_test

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/retention"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

// The concrete sqlite *DB must satisfy the optional vacuum hook.
var _ retention.Vacuumer = (*sqlite.DB)(nil)

// TestSqliteSevenDayPurge checks end to end that events older than 7 days go
// and newer ones stay, with vacuum running on the real driver.
func TestSqliteSevenDayPurge(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenDB(ctx, filepath.Join(t.TempDir(), "pk.db"), sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	ins := func(name string, at time.Time) store.Event {
		e, err := db.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: name,
			ContentType: "application/json", Body: []byte(`{}`), CreatedAt: at})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	old := ins("old", now.Add(-8*24*time.Hour))
	fresh := ins("fresh", now.Add(-6*24*time.Hour))

	rn, err := retention.New(db, retention.Options{Logger: slog.New(slog.DiscardHandler),
		Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	n, err := rn.RunOnce(ctx)
	if err != nil || n != 1 {
		t.Fatalf("RunOnce = %d, %v; want 1, nil", n, err)
	}
	if _, err := db.GetEvent(ctx, old.ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("old event: %v, want ErrNotFound", err)
	}
	if _, err := db.GetEvent(ctx, fresh.ID); err != nil {
		t.Fatalf("fresh event purged: %v", err)
	}
}
