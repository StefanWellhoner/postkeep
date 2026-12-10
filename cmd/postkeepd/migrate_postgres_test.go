//go:build postgres

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/postgres"
)

// execMigrate runs "postkeepd migrate" with args through execute, the way
// main does, and returns stdout, stderr, the exit status and the error.
func execMigrate(t *testing.T, args ...string) (stdout, stderr string, code int, err error) {
	t.Helper()
	var out, errb bytes.Buffer
	err = execute(context.Background(), append([]string{"migrate"}, args...), &out, &errb)
	var fin bytes.Buffer
	code = finish(err, &fin)
	return out.String(), errb.String() + fin.String(), code, err
}

// migrateEnv points "postkeepd migrate" at dsn through the environment, with
// no config file, as an init container would.
func migrateEnv(t *testing.T, dsn string) {
	t.Helper()
	clearMigrateEnv(t)
	t.Setenv("POSTKEEP_DATABASE_URL", dsn)
}

func TestMigratePostgresUpAndStatus(t *testing.T) {
	tests := []struct {
		name   string
		schema string
	}{
		{"default schema", ""},
		{"custom schema", "app_pk"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dsn := freshPGDatabase(t)
			migrateEnv(t, dsn)
			wantSchema := "postkeep"
			if tt.schema != "" {
				t.Setenv("POSTKEEP_DATABASE_SCHEMA", tt.schema)
				wantSchema = tt.schema
			}

			// Empty database: status is pending (3) and runs no DDL.
			out, errs, code, _ := execMigrate(t, "status")
			if code != exitPending {
				t.Fatalf("status on an empty database: code %d, want 3\n%s\n%s", code, out, errs)
			}
			for _, w := range []string{wantSchema + " (does not exist)", "applied version: 0", "pending 1 init", "pending 2 events_duplicates"} {
				if !strings.Contains(out, w) {
					t.Errorf("status output missing %q:\n%s", w, out)
				}
			}
			var n int
			c, err := pgx.Connect(t.Context(), dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close(t.Context())
			if err := c.QueryRow(t.Context(), "SELECT count(*) FROM pg_namespace WHERE nspname = $1", wantSchema).Scan(&n); err != nil || n != 0 {
				t.Fatalf("status created the schema: n=%d err=%v", n, err)
			}

			// up applies both and says so.
			out, errs, code, err = execMigrate(t, "up")
			if code != 0 || err != nil {
				t.Fatalf("up: code %d, %v\n%s\n%s", code, err, out, errs)
			}
			for _, w := range []string{"applied migration 1 init\n", "applied migration 2 events_duplicates\n", "schema " + wantSchema + ": applied 2 migrations\n"} {
				if !strings.Contains(out, w) {
					t.Errorf("up output missing %q:\n%s", w, out)
				}
			}
			if strings.Contains(out+errs, dsn) {
				t.Errorf("output contains the URL:\n%s\n%s", out, errs)
			}

			// up again is a no-op, and the default action is up.
			out, _, code, err = execMigrate(t)
			if code != 0 || err != nil || strings.Contains(out, "applied migration") || !strings.Contains(out, "schema "+wantSchema+" is up to date") {
				t.Fatalf("second up: code %d, %v\n%s", code, err, out)
			}

			// status is now current (0).
			out, errs, code, err = execMigrate(t, "status")
			if code != 0 || err != nil || !strings.Contains(out, "status:          current") || !strings.Contains(out, "applied version: 2") {
				t.Fatalf("status when current: code %d, %v\n%s\n%s", code, err, out, errs)
			}
			var opts postgres.Options
			opts.Schema = tt.schema
			if st, err := postgres.CheckSchemaVersion(t.Context(), dsn, opts); err != nil || !st.UpToDate() || st.Schema != wantSchema {
				t.Fatalf("schema after up: %+v, %v", st, err)
			}
		})
	}
}

func TestMigratePostgresSchemaAhead(t *testing.T) {
	dsn := freshPGDatabase(t)
	migrateEnv(t, dsn)
	if _, _, code, err := execMigrate(t, "up"); code != 0 {
		t.Fatalf("up: %d %v", code, err)
	}
	pgExec(t, dsn, "INSERT INTO postkeep.schema_migrations (version, name, applied_at) VALUES (999, 'future', 0)")
	for _, action := range []string{"status", "up"} {
		t.Run(action, func(t *testing.T) {
			out, errs, code, err := execMigrate(t, action)
			if code != 1 || !errors.Is(err, postkeep.ErrPostgresSchemaTooNew) {
				t.Fatalf("code %d, err %v, want 1 and ErrPostgresSchemaTooNew\n%s\n%s", code, err, out, errs)
			}
			if action == "status" && !strings.Contains(errs, "newer than this postkeepd knows") {
				t.Errorf("stderr lacks the plain-language message:\n%s", errs)
			}
		})
	}
}

// TestMigratePostgresOwnerRuntimeSplit is the ADR-0008 D7 flow end to end: the
// owner role migrates through database.migrate_url, and the daemon then runs
// as the runtime role with database.migrate=false and no CREATE anywhere.
func TestMigratePostgresOwnerRuntimeSplit(t *testing.T) {
	server := pgTestServer(t)
	seq := pgTestDBSeq.Add(1)
	owner := fmt.Sprintf("pk101_s4_owner_%d_%d", os.Getpid(), seq)
	app := fmt.Sprintf("pk101_s4_app_%d_%d", os.Getpid(), seq)
	const pw = "pk101-split-pw-31d8"
	admin, err := pgx.Connect(t.Context(), server)
	if err != nil {
		t.Fatalf("connect: %v", redactError(err, server))
	}
	defer admin.Close(t.Context())
	for _, r := range []string{owner, app} {
		if _, err := admin.Exec(t.Context(), "CREATE ROLE "+pgx.Identifier{r}.Sanitize()+" LOGIN PASSWORD '"+pw+"'"); err != nil {
			t.Fatalf("create role: %v", err)
		}
	}
	// Registered before the database, so it runs after the database is dropped.
	t.Cleanup(func() {
		for _, r := range []string{owner, app} {
			_, _ = admin.Exec(context.Background(), "DROP ROLE IF EXISTS "+pgx.Identifier{r}.Sanitize())
		}
	})
	dsn := freshPGDatabase(t)
	db := dbName(t, dsn)
	// The DBA's one-time setup from ADR-0008 D7.
	pgExec(t, dsn, fmt.Sprintf(`
CREATE SCHEMA postkeep AUTHORIZATION %[1]s;
GRANT USAGE ON SCHEMA postkeep TO %[2]s;
ALTER DEFAULT PRIVILEGES FOR ROLE %[1]s IN SCHEMA postkeep GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO %[2]s;
GRANT CONNECT ON DATABASE %[3]s TO %[1]s, %[2]s;`,
		pgx.Identifier{owner}.Sanitize(), pgx.Identifier{app}.Sanitize(), pgx.Identifier{db}.Sanitize()))
	ownerURL := withUser(t, dsn, owner, pw)
	appURL := withUser(t, dsn, app, pw)

	clearMigrateEnv(t)
	t.Setenv("POSTKEEP_DATABASE_URL", appURL)

	// The runtime role cannot run DDL, and the error does not leak either URL.
	out, errs, code, err := execMigrate(t, "up")
	if code != 1 || err == nil {
		t.Fatalf("up as the runtime role: code %d, err %v\n%s\n%s", code, err, out, errs)
	}
	if strings.Contains(err.Error()+errs, pw) {
		t.Fatalf("error leaks the password: %v", err)
	}
	// The owner's URL runs the migrations, and only migrate reads it.
	t.Setenv("POSTKEEP_DATABASE_MIGRATE_URL", ownerURL)
	out, errs, code, err = execMigrate(t, "up")
	if code != 0 || err != nil || !strings.Contains(out, "schema postkeep: applied 2 migrations") {
		t.Fatalf("up as the owner: code %d, err %v\n%s\n%s", code, err, out, errs)
	}
	if strings.Contains(out+errs, pw) {
		t.Fatalf("output leaks the password:\n%s\n%s", out, errs)
	}
	// status needs only SELECT, so the runtime URL works for it as well.
	t.Setenv("POSTKEEP_DATABASE_MIGRATE_URL", "")
	if out, errs, code, err = execMigrate(t, "status"); code != 0 {
		t.Fatalf("status as the runtime role: code %d, err %v\n%s\n%s", code, err, out, errs)
	}
	// The daemon runs as the runtime role with no DDL.
	logs, errc, cancel := startPGDaemon(t, appURL, "  migrate: false\n  migrate_url: "+fmt.Sprintf("%q", ownerURL)+"\n")
	if err := stopDaemon(t, errc, cancel); err != nil {
		t.Fatalf("daemon as the runtime role: %v\n%s", err, logs)
	}
	if strings.Contains(logs.String(), pw) {
		t.Fatalf("daemon logs leak the password:\n%s", logs)
	}
}

func dbName(t *testing.T, dsn string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimPrefix(u.Path, "/")
}

func withUser(t *testing.T, dsn, user, pw string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(user, pw)
	return u.String()
}

func TestMigratePostgresErrorsDoNotLeak(t *testing.T) {
	pgTestServer(t)
	prev := connectRetry
	var clk atomic.Int64
	connectRetry = retryPolicy{
		window:  2 * time.Second,
		initial: time.Second,
		max:     time.Second,
		now:     func() time.Time { return time.Unix(clk.Load(), 0) },
		sleep:   func(_ context.Context, d time.Duration) error { clk.Add(int64(d / time.Second)); return nil },
	}
	t.Cleanup(func() { connectRetry = prev })
	tests := []struct {
		name string
		url  string
		want string
	}{
		{"unreachable", "postgres://u:" + dbSecret + "@127.0.0.1:1/db?sslmode=disable", "not reachable"},
		{"unparsable", "postgres://u:" + dbSecret + "@h/db?sslmode=bogus", "cannot parse the Postgres URL"},
	}
	for _, tt := range tests {
		for _, action := range []string{"up", "status"} {
			t.Run(tt.name+"/"+action, func(t *testing.T) {
				migrateEnv(t, tt.url)
				out, errs, code, err := execMigrate(t, action)
				if code != 1 || err == nil || !strings.Contains(err.Error(), tt.want) {
					t.Fatalf("code %d, err %v, want 1 and %q\n%s", code, err, tt.want, errs)
				}
				all := out + errs + err.Error()
				if strings.Contains(all, dbSecret) || strings.Contains(all, "postgres://") {
					t.Fatalf("leaks the URL or password:\n%s", all)
				}
			})
		}
	}
}

func TestMigratePoolApplicationNameAndSize(t *testing.T) {
	tests := []struct {
		name     string
		url      string
		maxConns int32
		wantApp  string
		wantMax  int32
	}{
		{"migrate default", "postgres://h/db", 0, "postkeepd-migrate", 2},
		{"url application_name wins", "postgres://h/db?application_name=dba-tool", 0, "dba-tool", 2},
		{"pool_max_conns in the url", "postgres://h/db?pool_max_conns=7", 0, "postkeepd-migrate", 7},
		{"database.max_conns wins", "postgres://h/db?pool_max_conns=7", 3, "postkeepd-migrate", 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{Database: DatabaseConfig{MaxConns: tt.maxConns}}
			pool, _, gotMax, err := newPostgresPool(t.Context(), cfg, tt.url, postgresMigrateApplicationName, defaultMigrateMaxConns)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			if got := pool.Config().ConnConfig.RuntimeParams["application_name"]; got != tt.wantApp {
				t.Errorf("application_name = %q, want %q", got, tt.wantApp)
			}
			if gotMax != tt.wantMax || pool.Config().MaxConns != tt.wantMax {
				t.Errorf("max conns = %d / %d, want %d", gotMax, pool.Config().MaxConns, tt.wantMax)
			}
		})
	}
}
