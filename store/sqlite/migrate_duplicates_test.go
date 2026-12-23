package sqlite_test

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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

// sqliteV7Statements returns the SQL statements in 0007, comments stripped.
func sqliteV7Statements(t *testing.T) []string {
	t.Helper()
	raw, err := os.ReadFile("migrations/0007_events_duplicates.sql")
	if err != nil {
		t.Fatal(err)
	}
	var stmts []string
	var buf []byte
	for _, line := range strings.Split(string(raw), "\n") {
		if i := strings.Index(line, "--"); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		buf = append(buf, line...)
		buf = append(buf, '\n')
		if strings.HasSuffix(line, ";") {
			s := strings.TrimSpace(string(buf))
			stmts = append(stmts, strings.TrimSuffix(s, ";"))
			buf = buf[:0]
		}
	}
	if len(stmts) != 6 {
		t.Fatalf("0007 statements = %d, want 6 (2 ALTER, 2 UPDATE, DROP, CREATE)", len(stmts))
	}
	return stmts
}

func applySQLiteThrough(t *testing.T, raw *sql.DB, through int64) {
	t.Helper()
	migs, err := sqlite.LoadMigrationsForTest()
	if err != nil {
		t.Fatal(err)
	}
	var keep []migrate.Migration
	for _, m := range migs {
		if m.Version <= through {
			keep = append(keep, m)
		}
	}
	if err := migrate.Apply(context.Background(), raw, keep); err != nil {
		t.Fatal(err)
	}
}

// TestMigrateDuplicatesBackfillUsesIndex guards the SQLite 0007 backfill
// against a quadratic plan: both UPDATEs must use events_dedupe_idx (the
// partial index still present at schema 6) rather than a full scan per row.
func TestMigrateDuplicatesBackfillUsesIndex(t *testing.T) {
	ctx := context.Background()
	raw, err := sql.Open("sqlite", "file:v7plan?mode=memory&cache=shared")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	applySQLiteThrough(t, raw, 6)
	stmts := sqliteV7Statements(t)
	for _, s := range stmts[:2] { // the two ALTERs
		if _, err := raw.ExecContext(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	for i, upd := range stmts[2:4] {
		rows, err := raw.QueryContext(ctx, "EXPLAIN QUERY PLAN "+upd)
		if err != nil {
			t.Fatalf("explain update %d: %v", i+1, err)
		}
		var plan []string
		for rows.Next() {
			var id, parent, notused int
			var detail string
			if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			plan = append(plan, detail)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		t.Logf("update %d plan:\n  %s", i+1, strings.Join(plan, "\n  "))
		if err := checkBackfillPlan(plan); err != nil {
			t.Errorf("update %d: %v\nplan:\n  %s", i+1, err, strings.Join(plan, "\n  "))
		}
	}
}

// checkBackfillPlan fails on a subquery that scans events without the
// partial index: a bare SCAN of an alias, or a SEARCH of events that
// does not name events_dedupe_idx. The outer UPDATE may SCAN events.
func checkBackfillPlan(plan []string) error {
	var usedIndex bool
	for _, d := range plan {
		u := strings.ToUpper(d)
		isSearch := strings.Contains(u, "SEARCH")
		isScan := strings.Contains(u, "SCAN")
		if !isSearch && !isScan {
			continue
		}
		usesIdx := strings.Contains(u, "INDEX EVENTS_DEDUPE_IDX") || strings.Contains(u, "COVERING INDEX EVENTS_DEDUPE_IDX")
		// Subquery aliases in 0007 are f (and historically d). A SCAN of
		// those, or a SEARCH of events/f/d with no index, is the quadratic plan.
		alias := subqueryAlias(d)
		if alias != "" && alias != "events" {
			if isScan && !usesIdx {
				return fmt.Errorf("bare SCAN of %s: %s", alias, d)
			}
			if isSearch && !usesIdx {
				return fmt.Errorf("index-less SEARCH of %s: %s", alias, d)
			}
		}
		if usesIdx {
			usedIndex = true
		}
	}
	if !usedIndex {
		return fmt.Errorf("plan does not use events_dedupe_idx")
	}
	return nil
}

func subqueryAlias(detail string) string {
	fields := strings.Fields(detail)
	for i, f := range fields {
		switch strings.ToUpper(f) {
		case "SCAN", "SEARCH":
			if i+1 < len(fields) {
				return strings.TrimSuffix(fields[i+1], ")")
			}
		}
	}
	return ""
}

// TestMigrateDuplicatesBackfillTiming seeds a v6 database with 20k keyed
// rows (about 10% of keys duplicated) and checks the 0007 backfill stays
// well under the quadratic cost (seconds at 10k rows). It is a generous
// sanity bound, not a microbenchmark.
func TestMigrateDuplicatesBackfillTiming(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v6-timing.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	applySQLiteThrough(t, raw, 6)

	const n = 20000
	tx, err := raw.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	ins, err := tx.PrepareContext(ctx, `INSERT INTO events (created_at, source, endpoint, content_type, headers, body, dedupe_key)
		VALUES (1, 'webhook', 'orders', 'application/json', '{}', x'7b7d', ?)`)
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		key := fmt.Sprintf("k-%d", i)
		if _, err := ins.ExecContext(ctx, key); err != nil {
			t.Fatal(err)
		}
		if i%10 == 0 {
			if _, err := ins.ExecContext(ctx, key); err != nil {
				t.Fatal(err)
			}
		}
	}
	// Empty keys must stay uncoalesced and not inflate the timed updates.
	for range 100 {
		if _, err := ins.ExecContext(ctx, ""); err != nil {
			t.Fatal(err)
		}
	}
	ins.Close()
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	stmts := sqliteV7Statements(t)
	for _, s := range stmts[:2] {
		if _, err := raw.ExecContext(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	start := time.Now()
	for i, upd := range stmts[2:4] {
		if _, err := raw.ExecContext(ctx, upd); err != nil {
			t.Fatalf("update %d: %v", i+1, err)
		}
	}
	elapsed := time.Since(start)
	t.Logf("0007 backfill of %d keyed rows (+100 empty) took %s", n+n/10, elapsed)
	// The fixed plan is ~15 ms at 10k and ~0.5 s at 200k on x86. The
	// quadratic plan was ~8 s at 10k. Five seconds leaves a wide margin
	// for a loaded CI runner without letting the old plan through.
	// Under -race the backfill is slower than this bound on the arm64 CI
	// runner (8.17s on the Pi), so only the wall-clock assertion is skipped
	// there; the elapsed time is still logged above. The quadratic-plan guard
	// is TestMigrateDuplicatesBackfillUsesIndex, which checks the 0007 plan
	// with EXPLAIN QUERY PLAN and doesn't depend on timing.
	switch {
	case raceEnabled:
		t.Log("skipping the 5s backfill timing bound under -race")
	case elapsed > 5*time.Second:
		t.Fatalf("0007 backfill took %s, want well under 5s (quadratic plan is several seconds at 10k)", elapsed)
	}

	var groups, later, maxCount int
	if err := raw.QueryRowContext(ctx, `SELECT
		(SELECT COUNT(*) FROM events WHERE dedupe_key <> '' AND duplicate_of IS NULL),
		(SELECT COUNT(*) FROM events WHERE duplicate_of IS NOT NULL),
		(SELECT MAX(duplicate_count) FROM events)`).Scan(&groups, &later, &maxCount); err != nil {
		t.Fatal(err)
	}
	if later != n/10 || groups != n || maxCount != 1 {
		t.Fatalf("backfill: live groups=%d later=%d max_count=%d, want %d, %d, 1", groups, later, maxCount, n, n/10)
	}
}
