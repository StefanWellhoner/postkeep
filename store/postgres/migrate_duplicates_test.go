package postgres_test

import (
	"os"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/postgres"
)

// TestMigrateDuplicatesWithExistingKeys covers ADR-0007's upgrade path: a
// database at schema 1 that already holds several events per dedupe key
// must migrate without deleting events or rewriting keys, mark the later
// rows as duplicates of the earliest one, then suppress new redeliveries.
// The hand-run down migration must restore schema 1 without losing rows.
func TestMigrateDuplicatesWithExistingKeys(t *testing.T) {
	ctx := t.Context()
	dsn := emptyDB(t)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })
	if err := postgres.ApplyMigrationsThroughForTest(ctx, conn, 1); err != nil {
		t.Fatal(err)
	}
	// ids 1..6: orders/k1 x3 (1, 2, 4), refunds/k1 (3), two empty keys (5, 6).
	seed := []struct{ endpoint, key string }{
		{"orders", "k1"}, {"orders", "k1"}, {"refunds", "k1"}, {"orders", "k1"}, {"orders", ""}, {"orders", ""},
	}
	for _, s := range seed {
		if _, err := conn.Exec(ctx, `INSERT INTO postkeep.events (created_at, source, endpoint, content_type, headers, body, dedupe_key)
			VALUES (now(), 'webhook', $1, 'application/json', '{}', '\x7b7d', $2)`, s.endpoint, s.key); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := conn.Exec(ctx, `INSERT INTO postkeep.queues (name, created_at, updated_at) VALUES ('q', now(), now())`); err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, `INSERT INTO postkeep.jobs (queue, kind, args, event_id, max_attempts, original_max_attempts, scheduled_at, created_at, updated_at)
		VALUES ('q', 'deliver', '\x7b7d', 2, 1, 1, now(), now(), now())`); err != nil {
		t.Fatal(err)
	}

	db, err := postgres.OpenDB(ctx, dsn, postgres.Options{})
	if err != nil {
		t.Fatalf("OpenDB on schema 1 with duplicate keys: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	type row struct {
		id    int64
		key   string
		count int32
		of    *int64
	}
	readRows := func() []row {
		t.Helper()
		rows, err := db.Pool().Query(ctx, `SELECT id, dedupe_key, duplicate_count, duplicate_of FROM postkeep.events ORDER BY id`)
		if err != nil {
			t.Fatal(err)
		}
		out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (row, error) {
			var x row
			return x, r.Scan(&x.id, &x.key, &x.count, &x.of)
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	one := int64(1)
	want := []row{
		{1, "k1", 2, nil}, {2, "k1", 0, &one}, {3, "k1", 0, nil}, {4, "k1", 0, &one}, {5, "", 0, nil}, {6, "", 0, nil},
	}
	got := readRows()
	if !slices.EqualFunc(got, want, func(a, b row) bool {
		return a.id == b.id && a.key == b.key && a.count == b.count &&
			(a.of == nil) == (b.of == nil) && (a.of == nil || *a.of == *b.of)
	}) {
		t.Fatalf("rows after migrate = %+v, want %+v", got, want)
	}

	ev, err := db.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "orders", ContentType: "application/json", DedupeKey: "k1"})
	if err != nil {
		t.Fatal(err)
	}
	if ev.ID != 1 || ev.DuplicateCount != 3 {
		t.Fatalf("redelivery after migrate = id %d count %d, want id 1 count 3", ev.ID, ev.DuplicateCount)
	}

	down, err := os.ReadFile("migrations/0002_events_duplicates.down.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Pool().Exec(ctx, string(down)); err != nil {
		t.Fatalf("down migration: %v", err)
	}
	if got := appliedVersions(t, db.Pool()); !slices.Equal(got, []int64{1}) {
		t.Fatalf("applied after down = %v, want [1]", got)
	}
	var n int
	if err := db.Pool().QueryRow(ctx, `SELECT count(*) FROM postkeep.events`).Scan(&n); err != nil || n != 6 {
		t.Fatalf("events after down = %d (err %v), want 6", n, err)
	}
	var cols int
	if err := db.Pool().QueryRow(ctx, `SELECT count(*) FROM information_schema.columns
		WHERE table_schema = 'postkeep' AND table_name = 'events' AND column_name LIKE 'duplicate_%'`).Scan(&cols); err != nil || cols != 0 {
		t.Fatalf("duplicate_* columns after down = %d (err %v), want 0", cols, err)
	}
	_ = db.Close()

	// Up again on the same data.
	db2, err := postgres.OpenDB(ctx, dsn, postgres.Options{})
	if err != nil {
		t.Fatalf("re-apply after down: %v", err)
	}
	t.Cleanup(func() { _ = db2.Close() })
	got1, err := db2.GetEvent(ctx, 1)
	if err != nil || got1.DuplicateCount != 2 {
		t.Fatalf("event 1 after re-apply: DuplicateCount = %d (err %v), want 2", got1.DuplicateCount, err)
	}
}
