package sqlite_test

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/internal/migrate"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

// TestMigrateDuplicatesFromV010 covers ADR-0007's upgrade path: a v0.1.0
// database (schema 5) that already holds several events per dedupe key must
// migrate without deleting events or rewriting keys, mark the later rows as
// duplicates of the earliest one, then suppress new redeliveries. The
// hand-run down migration must restore schema 6 without losing rows.
func TestMigrateDuplicatesFromV010(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v010.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	migs, err := sqlite.LoadMigrationsForTest()
	if err != nil {
		t.Fatal(err)
	}
	var v010 []migrate.Migration
	for _, m := range migs {
		if m.Version <= 5 {
			v010 = append(v010, m)
		}
	}
	if err := migrate.Apply(ctx, raw, v010); err != nil {
		t.Fatal(err)
	}
	// ids 1..6: orders/k1 x3 (1, 2, 4), refunds/k1 (3), two empty keys (5, 6).
	seed := []struct{ endpoint, key string }{
		{"orders", "k1"}, {"orders", "k1"}, {"refunds", "k1"}, {"orders", "k1"}, {"orders", ""}, {"orders", ""},
	}
	for i, s := range seed {
		if _, err := raw.ExecContext(ctx, `INSERT INTO events (created_at, source, endpoint, content_type, headers, body, dedupe_key)
			VALUES (?, 'webhook', ?, 'application/json', '{}', x'7b7d', ?)`, i+1, s.endpoint, s.key); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := raw.ExecContext(ctx, `INSERT INTO queues (name, paused, created_at, updated_at) VALUES ('q', 0, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, `INSERT INTO jobs (queue, kind, args, event_id, state, attempt, max_attempts, original_max_attempts, scheduled_at, created_at, updated_at)
		VALUES ('q', 'deliver', x'', 2, 'pending', 0, 1, 1, 1, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := sqlite.OpenDB(ctx, path, sqlite.Options{})
	if err != nil {
		t.Fatalf("OpenDB on v0.1.0 with duplicate keys: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	w := db.RawForTest()

	type row struct {
		id, count int64
		key       string
		of        sql.NullInt64
	}
	rows, err := w.QueryContext(ctx, `SELECT id, dedupe_key, duplicate_count, duplicate_of FROM events ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	var got []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.id, &r.key, &r.count, &r.of); err != nil {
			t.Fatal(err)
		}
		got = append(got, r)
	}
	rows.Close()
	of1 := sql.NullInt64{Int64: 1, Valid: true}
	want := []row{
		{1, 2, "k1", sql.NullInt64{}}, {2, 0, "k1", of1}, {3, 0, "k1", sql.NullInt64{}},
		{4, 0, "k1", of1}, {5, 0, "", sql.NullInt64{}}, {6, 0, "", sql.NullInt64{}},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("rows after migrate = %+v, want %+v", got, want)
	}

	ev := must(db.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "orders", ContentType: "application/json", DedupeKey: "k1"})).get(t)
	if ev.ID != 1 || ev.DuplicateCount != 3 {
		t.Fatalf("redelivery after migrate = id %d count %d, want id 1 count 3", ev.ID, ev.DuplicateCount)
	}
	var fk int
	if err := w.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&fk); err != nil || fk != 0 {
		t.Fatalf("foreign_key_check = %d err=%v", fk, err)
	}

	down, err := os.ReadFile("migrations/0007_events_duplicates.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w.ExecContext(ctx, string(down)); err != nil {
		t.Fatalf("down migration: %v", err)
	}
	var n, cols, maxV int
	if err := w.QueryRowContext(ctx, `SELECT COUNT(*) FROM events`).Scan(&n); err != nil || n != 6 {
		t.Fatalf("events after down = %d (err %v), want 6", n, err)
	}
	if err := w.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_table_info('events') WHERE name LIKE 'duplicate_%'`).Scan(&cols); err != nil || cols != 0 {
		t.Fatalf("duplicate_* columns after down = %d (err %v), want 0", cols, err)
	}
	if err := w.QueryRowContext(ctx, `SELECT MAX(version) FROM schema_migrations`).Scan(&maxV); err != nil || maxV != 6 {
		t.Fatalf("schema version after down = %d (err %v), want 6", maxV, err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	// Up again on the same data.
	db2, err := sqlite.OpenDB(ctx, path, sqlite.Options{})
	if err != nil {
		t.Fatalf("re-apply after down: %v", err)
	}
	t.Cleanup(func() { _ = db2.Close() })
	if got := must(db2.GetEvent(ctx, 1)).get(t); got.DuplicateCount != 2 {
		t.Fatalf("event 1 after re-apply: DuplicateCount = %d, want 2", got.DuplicateCount)
	}
}
