package postgres_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/drivertest"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/postgres"
)

// The pooler test (ADR-0008 D5) runs the conformance suite through
// PgBouncer in transaction mode with max_prepared_statements=0, using the
// documented pooled recipe: LISTEN off and
// default_query_exec_mode=cache_describe in the URL. (pgx's default mode
// needs named prepared statements on the server connection. The exec and
// simple_protocol modes send []byte parameters as bytea text, which the
// jsonb headers column rejects, so the ADR's original "exec" recipe fails
// this suite; see the PK-105 note in ADR-0008 D5.)
//
// POSTKEEP_TEST_PGBOUNCER_URL is a postgres:// URL that reaches the same
// server as POSTKEEP_TEST_POSTGRES_URL through PgBouncer. PgBouncer must
// route any database name to that server (a "*" entry), so each case's
// fresh database is reachable through it, and the URL's user must be in
// admin_users or stats_users, so the test can confirm pool_mode. Databases
// are still created, migrated and dropped over the direct URL: migrations
// belong on a direct connection (ADR-0008 D5, D6). Without the URL the test
// skips, unless POSTKEEP_REQUIRE_PGBOUNCER=1 (set where CI runs it).
const (
	envPgBouncerURL     = "POSTKEEP_TEST_PGBOUNCER_URL"
	envRequirePgBouncer = "POSTKEEP_REQUIRE_PGBOUNCER"

	// pooledExecMode is the pgx exec mode docs/postgres.md documents for
	// transaction poolers.
	pooledExecMode = "cache_describe"
)

func TestPgBouncerTransactionModeDriverSuite(t *testing.T) {
	pooled := requirePgBouncer(t)
	requirePG(t)

	drivertest.Run(t, func(t *testing.T) (store.Store, func()) {
		name := createDB(t, pg.template)
		u := *pooled
		u.Path = "/" + name
		ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
		defer cancel()
		// SkipMigrate: the template is already migrated, and the pooled
		// path is the runtime path. DisableListen is database.listen=false.
		db, err := postgres.OpenDB(ctx, u.String(), postgres.Options{DisableListen: true, SkipMigrate: true})
		if err != nil {
			t.Fatalf("OpenDB through PgBouncer: %v", err)
		}
		// Registered after createDB's drop, so it runs first.
		t.Cleanup(func() {
			if err := db.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		})
		return db, nil
	})
}

// requirePgBouncer returns the pooled URL, or skips (fails with
// POSTKEEP_REQUIRE_PGBOUNCER=1) when it is not set. It fails unless the URL
// carries the documented exec mode and PgBouncer reports
// pool_mode=transaction, so the suite can never pass against a direct
// connection or a session pooler by mistake.
func requirePgBouncer(t *testing.T) *url.URL {
	t.Helper()
	raw := os.Getenv(envPgBouncerURL)
	if raw == "" {
		if os.Getenv(envRequirePgBouncer) == "1" {
			t.Fatalf("%s is not set but %s=1", envPgBouncerURL, envRequirePgBouncer)
		}
		t.Skipf("set %s to run the PgBouncer test", envPgBouncerURL)
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		// Never echo the URL: it may carry a password.
		t.Fatalf("%s must be a postgres:// URL", envPgBouncerURL)
	}
	if got := u.Query().Get("default_query_exec_mode"); got != pooledExecMode {
		t.Fatalf("%s must set default_query_exec_mode=%s (the documented pooled recipe), got %q", envPgBouncerURL, pooledExecMode, got)
	}
	mode, err := pgBouncerSetting(t.Context(), u, "pool_mode")
	if err != nil {
		t.Fatalf("read pool_mode from the PgBouncer admin console: %v", err)
	}
	if mode != "transaction" {
		t.Fatalf("PgBouncer pool_mode is %q, want transaction", mode)
	}
	return u
}

// pgBouncerSetting reads one key from SHOW CONFIG on PgBouncer's admin
// console (the virtual "pgbouncer" database), which only speaks the simple
// query protocol.
func pgBouncerSetting(ctx context.Context, pooled *url.URL, key string) (string, error) {
	u := *pooled
	u.Path = "/pgbouncer"
	q := u.Query()
	q.Set("default_query_exec_mode", "simple_protocol")
	u.RawQuery = q.Encode()
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cfg, err := pgx.ParseConfig(u.String())
	if err != nil {
		return "", fmt.Errorf("parse URL: %w", err) // pgx redacts the password
	}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return "", fmt.Errorf("connect: %w", err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	rows, err := conn.Query(ctx, "SHOW CONFIG")
	if err != nil {
		return "", fmt.Errorf("SHOW CONFIG: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		vals, err := rows.Values()
		if err != nil {
			return "", fmt.Errorf("read row: %w", err)
		}
		if len(vals) >= 2 && fmt.Sprint(vals[0]) == key {
			return fmt.Sprint(vals[1]), nil
		}
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("SHOW CONFIG rows: %w", err)
	}
	return "", fmt.Errorf("SHOW CONFIG has no %q", key)
}
