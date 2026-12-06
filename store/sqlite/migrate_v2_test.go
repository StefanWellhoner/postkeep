package sqlite_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/internal/migrate"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

// A database that only has the v1 schema must pick up PK-35 columns on Open,
// and pre-existing attempts must come back with NULL HTTP metadata.
func TestMigrateAttemptMetadataFromV1(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v1.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	migs, err := sqlite.LoadMigrationsForTest()
	if err != nil {
		t.Fatal(err)
	}
	var v1 []migrate.Migration
	for _, m := range migs {
		if m.Version == 1 {
			v1 = append(v1, m)
		}
	}
	if len(v1) != 1 {
		t.Fatalf("v1 migrations = %d", len(v1))
	}
	if err := migrate.Apply(ctx, raw, v1); err != nil {
		t.Fatal(err)
	}
	now := int64(1)
	if _, err := raw.ExecContext(ctx, `INSERT INTO queues (name, paused, created_at, updated_at) VALUES ('q', 0, ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, `INSERT INTO jobs (queue, kind, args, state, attempt, max_attempts, scheduled_at, created_at, updated_at)
		VALUES ('q', 'k', x'', 'completed', 1, 1, ?, ?, ?)`, now, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, `INSERT INTO job_attempts (job_id, number, started_at, finished_at, error, output)
		VALUES (1, 1, ?, ?, '', ?)`, now, now, []byte("old")); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := sqlite.OpenDB(ctx, path, sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	var versions []int64
	rows, err := db.RawForTest().QueryContext(ctx, "SELECT version FROM schema_migrations ORDER BY version")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		versions = append(versions, v)
	}
	rows.Close()
	if !slices.Equal(versions, []int64{1, 2, 3, 4, 5, 6, 7}) {
		t.Fatalf("schema versions = %v, want [1 2 3 4 5 6 7]", versions)
	}

	job := must(db.GetJob(ctx, 1)).get(t)
	if job.MaxAttempts != 1 || job.OriginalMaxAttempts != 1 {
		t.Fatalf("migrated job budget = max %d original %d, want 1 and 1", job.MaxAttempts, job.OriginalMaxAttempts)
	}

	atts := must(db.ListAttempts(ctx, 1, 0)).get(t)
	if len(atts) != 1 || string(atts[0].Output) != "old" {
		t.Fatalf("attempts = %+v", atts)
	}
	if atts[0].HTTPStatus != nil || atts[0].OutputTruncated || atts[0].OutputOriginalSize != nil {
		t.Fatalf("migrated attempt has unexpected metadata: %+v", atts[0])
	}
}

// A database that already has the v2 schema must pick up the PK-73
// (state, scheduled_at) index on Open.
func TestMigrateDisplayStateIndexFromV2(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v2.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	migs, err := sqlite.LoadMigrationsForTest()
	if err != nil {
		t.Fatal(err)
	}
	var uptoV2 []migrate.Migration
	for _, m := range migs {
		if m.Version <= 2 {
			uptoV2 = append(uptoV2, m)
		}
	}
	if len(uptoV2) != 2 {
		t.Fatalf("v1+v2 migrations = %d", len(uptoV2))
	}
	if err := migrate.Apply(ctx, raw, uptoV2); err != nil {
		t.Fatal(err)
	}
	var had string
	if err := raw.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='index' AND name='jobs_state_scheduled_at_idx'`).Scan(&had); err == nil {
		t.Fatal("index already present on v2 schema")
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := sqlite.OpenDB(ctx, path, sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	var name string
	if err := db.RawForTest().QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='index' AND name='jobs_state_scheduled_at_idx'`).Scan(&name); err != nil {
		t.Fatalf("index after Open: %v", err)
	}
	if name != "jobs_state_scheduled_at_idx" {
		t.Fatalf("index name = %q", name)
	}
}

// A database at v3 must pick up original_max_attempts on Open, backfilled
// from max_attempts (PK-89).
func TestMigrateOriginalMaxAttemptsFromV3(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v3.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	migs, err := sqlite.LoadMigrationsForTest()
	if err != nil {
		t.Fatal(err)
	}
	var uptoV3 []migrate.Migration
	for _, m := range migs {
		if m.Version <= 3 {
			uptoV3 = append(uptoV3, m)
		}
	}
	if len(uptoV3) != 3 {
		t.Fatalf("v1..v3 migrations = %d", len(uptoV3))
	}
	if err := migrate.Apply(ctx, raw, uptoV3); err != nil {
		t.Fatal(err)
	}
	now := int64(1)
	if _, err := raw.ExecContext(ctx, `INSERT INTO queues (name, paused, created_at, updated_at) VALUES ('q', 0, ?, ?)`, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, `INSERT INTO jobs (queue, kind, args, state, attempt, max_attempts, scheduled_at, created_at, updated_at)
		VALUES ('q', 'k', x'', 'failed', 2, 2, ?, ?, ?)`, now, now, now); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := sqlite.OpenDB(ctx, path, sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	var versions []int64
	rows, err := db.RawForTest().QueryContext(ctx, "SELECT version FROM schema_migrations ORDER BY version")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		versions = append(versions, v)
	}
	rows.Close()
	if !slices.Equal(versions, []int64{1, 2, 3, 4, 5, 6, 7}) {
		t.Fatalf("schema versions = %v, want [1 2 3 4 5 6 7]", versions)
	}

	job := must(db.GetJob(ctx, 1)).get(t)
	if job.Attempt != 2 || job.MaxAttempts != 2 || job.OriginalMaxAttempts != 2 {
		t.Fatalf("backfilled job = %+v, want attempt 2 max 2 original 2", job)
	}
}

// A v4 database picks up the original_max_attempts > 0 check on Open. Rows
// left at 0 are repaired from max_attempts first, and afterwards an insert
// or update that would store 0 is rejected (PK-90).
func TestMigrateOriginalMaxAttemptsCheckFromV4(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v4.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	migs, err := sqlite.LoadMigrationsForTest()
	if err != nil {
		t.Fatal(err)
	}
	var uptoV4 []migrate.Migration
	for _, m := range migs {
		if m.Version <= 4 {
			uptoV4 = append(uptoV4, m)
		}
	}
	if len(uptoV4) != 4 {
		t.Fatalf("v1..v4 migrations = %d", len(uptoV4))
	}
	if err := migrate.Apply(ctx, raw, uptoV4); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(ctx, `INSERT INTO queues (name, paused, created_at, updated_at) VALUES ('q', 0, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	// An insert path that forgot the column gets DEFAULT 0 at v4.
	if _, err := raw.ExecContext(ctx, `INSERT INTO jobs (queue, kind, args, state, attempt, max_attempts, scheduled_at, created_at, updated_at)
		VALUES ('q', 'k', x'', 'failed', 2, 2, 1, 1, 1)`); err != nil {
		t.Fatal(err)
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := sqlite.OpenDB(ctx, path, sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	job := must(db.GetJob(ctx, 1)).get(t)
	if job.OriginalMaxAttempts != 2 {
		t.Fatalf("repaired job = %+v, want original_max_attempts 2", job)
	}

	w := db.RawForTest()
	var ddl string
	if err := w.QueryRowContext(ctx, `SELECT sql FROM sqlite_master WHERE type='table' AND name='jobs'`).Scan(&ddl); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ddl, "CHECK (original_max_attempts > 0)") {
		t.Fatalf("jobs DDL missing CHECK: %s", ddl)
	}

	_, err = w.ExecContext(ctx, `INSERT INTO jobs (queue, kind, args, state, attempt, max_attempts, scheduled_at, created_at, updated_at)
		VALUES ('q', 'k', x'', 'pending', 0, 3, 1, 1, 1)`)
	if err == nil {
		t.Fatal("insert without original_max_attempts succeeded, want NOT NULL or CHECK failure")
	}
	_, err = w.ExecContext(ctx, `INSERT INTO jobs (queue, kind, args, state, attempt, max_attempts, original_max_attempts, scheduled_at, created_at, updated_at)
		VALUES ('q', 'k', x'', 'pending', 0, 3, 0, 1, 1, 1)`)
	if err == nil || !strings.Contains(err.Error(), "original_max_attempts") {
		t.Fatalf("insert original_max_attempts=0: err = %v, want check failure", err)
	}
	_, err = w.ExecContext(ctx, `UPDATE jobs SET original_max_attempts = 0 WHERE id = 1`)
	if err == nil || !strings.Contains(err.Error(), "original_max_attempts") {
		t.Fatalf("update to 0: err = %v, want check failure", err)
	}
	if _, err := w.ExecContext(ctx, `UPDATE jobs SET original_max_attempts = 5 WHERE id = 1`); err != nil {
		t.Fatalf("update to 5: %v", err)
	}

	// Attempt history must survive the rebuild, and ON DELETE CASCADE must
	// still point at jobs.
	if _, err := w.ExecContext(ctx, `INSERT INTO job_attempts (job_id, number, started_at, finished_at, error, output)
		VALUES (1, 1, 1, 1, '', x'')`); err != nil {
		t.Fatalf("insert attempt after rebuild: %v", err)
	}
	var n int
	if err := w.QueryRowContext(ctx, `SELECT COUNT(*) FROM job_attempts WHERE job_id = 1`).Scan(&n); err != nil || n != 1 {
		t.Fatalf("attempts after rebuild: n=%d err=%v", n, err)
	}
	if _, err := w.ExecContext(ctx, `DELETE FROM jobs WHERE id = 1`); err != nil {
		t.Fatalf("delete job: %v", err)
	}
	if err := w.QueryRowContext(ctx, `SELECT COUNT(*) FROM job_attempts WHERE job_id = 1`).Scan(&n); err != nil || n != 0 {
		t.Fatalf("attempts after job delete: n=%d err=%v, want cascade", n, err)
	}

	var fk int
	if err := w.QueryRowContext(ctx, `SELECT COUNT(*) FROM pragma_foreign_key_check`).Scan(&fk); err != nil || fk != 0 {
		t.Fatalf("foreign_key_check = %d err=%v", fk, err)
	}
}

// A database at v5 must pick up the events(endpoint) index on Open (PK-98).
func TestMigrateEventsEndpointIndexFromV5(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "v5.db")
	raw, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	migs, err := sqlite.LoadMigrationsForTest()
	if err != nil {
		t.Fatal(err)
	}
	var uptoV5 []migrate.Migration
	for _, m := range migs {
		if m.Version <= 5 {
			uptoV5 = append(uptoV5, m)
		}
	}
	if len(uptoV5) != 5 {
		t.Fatalf("v1..v5 migrations = %d", len(uptoV5))
	}
	if err := migrate.Apply(ctx, raw, uptoV5); err != nil {
		t.Fatal(err)
	}
	var had string
	if err := raw.QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='index' AND name='events_endpoint_idx'`).Scan(&had); err == nil {
		t.Fatal("index already present on v5 schema")
	}
	if err := raw.Close(); err != nil {
		t.Fatal(err)
	}

	db, err := sqlite.OpenDB(ctx, path, sqlite.Options{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })

	var versions []int64
	rows, err := db.RawForTest().QueryContext(ctx, "SELECT version FROM schema_migrations ORDER BY version")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var v int64
		if err := rows.Scan(&v); err != nil {
			t.Fatal(err)
		}
		versions = append(versions, v)
	}
	rows.Close()
	if !slices.Equal(versions, []int64{1, 2, 3, 4, 5, 6, 7}) {
		t.Fatalf("schema versions = %v, want [1 2 3 4 5 6 7]", versions)
	}

	var name string
	if err := db.RawForTest().QueryRowContext(ctx, `SELECT name FROM sqlite_master WHERE type='index' AND name='events_endpoint_idx'`).Scan(&name); err != nil {
		t.Fatalf("index after Open: %v", err)
	}
	if name != "events_endpoint_idx" {
		t.Fatalf("index name = %q", name)
	}
}
