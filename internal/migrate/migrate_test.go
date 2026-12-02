package migrate_test

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"testing/fstest"

	_ "modernc.org/sqlite"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/internal/migrate"
)

func openDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "m.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

var base = []migrate.Migration{
	{Version: 2, Name: "add_b", SQL: "CREATE TABLE b (id INTEGER PRIMARY KEY);"},
	{Version: 1, Name: "add_a", SQL: "CREATE TABLE a (id INTEGER PRIMARY KEY); INSERT INTO a (id) VALUES (1);"},
}

func TestApplyInOrderAndIdempotent(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	for i := range 2 {
		if err := migrate.Apply(ctx, db, base); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	got, err := migrate.Applied(ctx, db)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []int64{1, 2}) {
		t.Fatalf("applied = %v", got)
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM a").Scan(&n); err != nil || n != 1 {
		t.Fatalf("a rows = %d, err %v (migration ran twice?)", n, err)
	}

	// A later release adds version 3; only it is applied.
	next := append(slices.Clone(base), migrate.Migration{Version: 3, Name: "add_c", SQL: "CREATE TABLE c (id INTEGER);"})
	if err := migrate.Apply(ctx, db, next); err != nil {
		t.Fatal(err)
	}
	got, _ = migrate.Applied(ctx, db)
	if !slices.Equal(got, []int64{1, 2, 3}) {
		t.Fatalf("applied = %v", got)
	}
}

func TestApplyFailureRollsBack(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	bad := append(slices.Clone(base), migrate.Migration{
		Version: 3, Name: "broken",
		SQL: "CREATE TABLE c (id INTEGER); THIS IS NOT SQL;",
	})
	if err := migrate.Apply(ctx, db, bad); err == nil {
		t.Fatal("expected error")
	}
	got, _ := migrate.Applied(ctx, db)
	if !slices.Equal(got, []int64{1, 2}) {
		t.Fatalf("applied = %v, want [1 2]", got)
	}
	var n int
	if err := db.QueryRow("SELECT COUNT(*) FROM sqlite_master WHERE name = 'c'").Scan(&n); err != nil || n != 0 {
		t.Fatalf("table c exists after failed migration (n=%d err=%v)", n, err)
	}
}

func TestApplyRejectsNewerDatabase(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	if err := migrate.Apply(ctx, db, base); err != nil {
		t.Fatal(err)
	}
	err := migrate.Apply(ctx, db, base[1:]) // only version 1 known
	if !errors.Is(err, migrate.ErrUnknownVersion) {
		t.Fatalf("err = %v, want ErrUnknownVersion", err)
	}
}

func TestApplyValidation(t *testing.T) {
	tests := []struct {
		name string
		migs []migrate.Migration
		opts []migrate.Option
	}{
		{"duplicate", []migrate.Migration{{Version: 1, Name: "a", SQL: "SELECT 1"}, {Version: 1, Name: "b", SQL: "SELECT 1"}}, nil},
		{"zero version", []migrate.Migration{{Version: 0, Name: "a", SQL: "SELECT 1"}}, nil},
		{"empty sql", []migrate.Migration{{Version: 1, Name: "a", SQL: "  "}}, nil},
		{"bad table", base, []migrate.Option{migrate.WithTable("x; DROP TABLE a")}},
		{"bad schema", base, []migrate.Option{migrate.WithSchema("pk.x")}},
		{"dotted table", base, []migrate.Option{migrate.WithTable("main.versions")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := migrate.Apply(context.Background(), openDB(t), tt.migs, tt.opts...); err == nil {
				t.Fatal("expected error")
			}
		})
	}
}

func TestCustomTable(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	if err := migrate.Apply(ctx, db, base, migrate.WithTable("pk_versions")); err != nil {
		t.Fatal(err)
	}
	got, err := migrate.Applied(ctx, db, migrate.WithTable("pk_versions"))
	if err != nil || !slices.Equal(got, []int64{1, 2}) {
		t.Fatalf("applied = %v, err %v", got, err)
	}
}

// TestSchemaOnConn applies through a single *sql.Conn (how the Postgres
// driver holds its advisory lock) with a schema-qualified version table.
// SQLite names its default schema "main", so the qualified form is valid SQL.
func TestSchemaOnConn(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	conn, err := db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()

	opts := []migrate.Option{migrate.WithSchema("main"), migrate.WithTable("pk_versions")}
	for i := range 2 {
		if err := migrate.Apply(ctx, conn, base, opts...); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
	}
	got, err := migrate.Applied(ctx, conn, opts...)
	if err != nil || !slices.Equal(got, []int64{1, 2}) {
		t.Fatalf("applied = %v, err %v", got, err)
	}
	if err := migrate.EnsureApplied(ctx, conn, base, opts...); err != nil {
		t.Fatalf("EnsureApplied: %v", err)
	}
	var n int
	if err := conn.QueryRowContext(ctx, "SELECT COUNT(*) FROM main.pk_versions").Scan(&n); err != nil || n != 2 {
		t.Fatalf("main.pk_versions rows = %d, err %v", n, err)
	}
}

func TestFromFS(t *testing.T) {
	fsys := fstest.MapFS{
		"m/0002_second.sql": {Data: []byte("SELECT 2;")},
		"m/0001_first.sql":  {Data: []byte("SELECT 1;")},
		"m/README.md":       {Data: []byte("ignored")},
	}
	got, err := migrate.FromFS(fsys, "m")
	if err != nil {
		t.Fatal(err)
	}
	want := []migrate.Migration{
		{Version: 1, Name: "first", SQL: "SELECT 1;"},
		{Version: 2, Name: "second", SQL: "SELECT 2;"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}

func TestEnsureApplied(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		setup   func(*testing.T, *sql.DB)
		migs    []migrate.Migration
		wantErr error
	}{
		{
			name:    "no version table",
			setup:   func(*testing.T, *sql.DB) {},
			migs:    base,
			wantErr: migrate.ErrPending,
		},
		{
			name: "partial",
			setup: func(t *testing.T, db *sql.DB) {
				t.Helper()
				if err := migrate.Apply(ctx, db, base[:1]); err != nil {
					t.Fatal(err)
				}
			},
			migs:    base,
			wantErr: migrate.ErrPending,
		},
		{
			name: "complete",
			setup: func(t *testing.T, db *sql.DB) {
				t.Helper()
				if err := migrate.Apply(ctx, db, base); err != nil {
					t.Fatal(err)
				}
			},
			migs: base,
		},
		{
			name: "database ahead",
			setup: func(t *testing.T, db *sql.DB) {
				t.Helper()
				if err := migrate.Apply(ctx, db, base); err != nil {
					t.Fatal(err)
				}
			},
			migs:    base[1:], // only version 1 known
			wantErr: migrate.ErrUnknownVersion,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openDB(t)
			tt.setup(t, db)
			err := migrate.EnsureApplied(ctx, db, tt.migs)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("EnsureApplied: %v", err)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("EnsureApplied: %v, want %v", err, tt.wantErr)
			}
		})
	}
}
