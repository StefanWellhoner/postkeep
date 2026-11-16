package sqlite_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/internal/migrate"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

func TestReadyAfterOpen(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenDB(ctx, filepath.Join(t.TempDir(), "pk.db"), sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := db.Ready(ctx); err != nil {
		t.Fatalf("Ready after OpenDB: %v", err)
	}
}

func TestReadyFailsWhenMigrationsPending(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenDB(ctx, filepath.Join(t.TempDir(), "pk.db"), sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if _, err := db.RawForTest().ExecContext(ctx, "DELETE FROM schema_migrations WHERE version = (SELECT MAX(version) FROM schema_migrations)"); err != nil {
		t.Fatal(err)
	}
	err = db.Ready(ctx)
	if !errors.Is(err, migrate.ErrPending) {
		t.Fatalf("Ready = %v, want ErrPending", err)
	}
}

func TestReadyFailsAfterClose(t *testing.T) {
	ctx := context.Background()
	db, err := sqlite.OpenDB(ctx, filepath.Join(t.TempDir(), "pk.db"), sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := db.Ready(ctx); err == nil {
		t.Fatal("Ready after Close: want error")
	}
}
