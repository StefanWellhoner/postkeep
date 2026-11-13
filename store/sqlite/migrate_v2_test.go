package sqlite_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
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
	if !slices.Equal(versions, []int64{1, 2, 3, 4}) {
		t.Fatalf("schema versions = %v, want [1 2 3 4]", versions)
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
	if !slices.Equal(versions, []int64{1, 2, 3, 4}) {
		t.Fatalf("schema versions = %v, want [1 2 3 4]", versions)
	}

	job := must(db.GetJob(ctx, 1)).get(t)
	if job.Attempt != 2 || job.MaxAttempts != 2 || job.OriginalMaxAttempts != 2 {
		t.Fatalf("backfilled job = %+v, want attempt 2 max 2 original 2", job)
	}
}
