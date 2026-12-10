//go:build postgres

package main

import (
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

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/postgres"
)

func TestTLSWarningConditions(t *testing.T) {
	tests := []struct {
		url      string
		wantWarn bool
		wantMode string
	}{
		{"postgres://u:p@db.example.com/db", true, "prefer"},
		{"postgres://u:p@db.example.com/db?sslmode=prefer", true, "prefer"},
		{"postgres://u:p@db.example.com/db?sslmode=allow", true, "allow"},
		{"postgres://u:p@db.example.com/db?sslmode=disable", true, "disable"},
		{"postgres://u:p@db.example.com/db?sslmode=require", false, "require"},
		{"postgres://u:p@db.example.com/db?sslmode=verify-ca", false, "verify-ca"},
		{"postgres://u:p@db.example.com/db?sslmode=verify-full", false, "verify-full"},
		{"postgres://u:p@localhost/db?sslmode=disable", false, "disable"},
		{"postgres://u:p@127.0.0.1/db", false, "prefer"},
		{"postgres://u:p@[::1]/db?sslmode=allow", false, "allow"},
		{"postgres://u:p@/db?host=/var/run/postgresql", false, "disable"},
		{"postgres://u:p@localhost,db.example.com/db?sslmode=disable", true, "disable"},
	}
	for _, tt := range tests {
		t.Run(tt.url, func(t *testing.T) {
			cc, err := pgx.ParseConfig(tt.url)
			if err != nil {
				t.Fatal(err)
			}
			info := describePostgres(cc, tt.url, "")
			if got := tlsWarningNeeded(info); got != tt.wantWarn {
				t.Errorf("tlsWarningNeeded = %v, want %v (info %+v)", got, tt.wantWarn, info)
			}
			if info.sslmode != tt.wantMode {
				t.Errorf("sslmode = %q, want %q", info.sslmode, tt.wantMode)
			}
			if info.schema != "postkeep" {
				t.Errorf("schema = %q", info.schema)
			}
		})
	}
}

func TestPostgresMaxConns(t *testing.T) {
	tests := []struct {
		configured int32
		url        string
		want       int32
		wantErr    bool
	}{
		{0, "postgres://h/db", 4, false},
		{0, "postgres://h/db?pool_max_conns=9", 9, false},
		{3, "postgres://h/db?pool_max_conns=9", 3, false},
		{-1, "postgres://h/db", 0, true},
	}
	for _, tt := range tests {
		cc, err := pgx.ParseConfig(tt.url)
		if err != nil {
			t.Fatal(err)
		}
		got, err := postgresMaxConns(tt.configured, cc)
		if (err != nil) != tt.wantErr || got != tt.want {
			t.Errorf("configured=%d url=%s: got %d, %v", tt.configured, tt.url, got, err)
		}
	}
}

// pgTestServer returns the test server URL, or skips.
func pgTestServer(t *testing.T) string {
	t.Helper()
	u := os.Getenv("POSTKEEP_TEST_POSTGRES_URL")
	if u == "" {
		t.Skip("POSTKEEP_TEST_POSTGRES_URL not set")
	}
	return u
}

var pgTestDBSeq atomic.Int64

// freshPGDatabase creates an empty database on the test server and returns a
// URL for it.
func freshPGDatabase(t *testing.T) string {
	t.Helper()
	server := pgTestServer(t)
	admin, err := pgx.Connect(context.Background(), server)
	if err != nil {
		t.Fatalf("connect to test server: %v", redactError(err, server))
	}
	defer admin.Close(context.Background())
	name := fmt.Sprintf("pk101_s3_%d_%d", os.Getpid(), pgTestDBSeq.Add(1))
	if _, err := admin.Exec(context.Background(), "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		a, err := pgx.Connect(context.Background(), server)
		if err != nil {
			return
		}
		defer a.Close(context.Background())
		_, _ = a.Exec(context.Background(), "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
	})
	u, err := url.Parse(server)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

func pgExec(t *testing.T, dsn, sql string) {
	t.Helper()
	c, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatalf("connect: %v", redactError(err, dsn))
	}
	defer c.Close(context.Background())
	if _, err := c.Exec(context.Background(), sql); err != nil {
		t.Fatal(err)
	}
}

// startPGDaemon runs postkeepd with database.url set to dsn and extra
// database YAML. It returns logs and the run error once stopped (or failed
// to start).
func startPGDaemon(t *testing.T, dsn, dbYAML string) (*syncBuf, <-chan error, context.CancelFunc) {
	t.Helper()
	cfg := writeConfig(t, "c.yaml", fmt.Sprintf(dbTestHead+"db: ignored.db\ndatabase:\n  url: %q\n%s", dsn, dbYAML))
	ctx, cancel := context.WithCancel(context.Background())
	logs := &syncBuf{}
	errc := make(chan error, 1)
	var errcOut <-chan error = errc
	started := make(chan struct{})
	go func() {
		errc <- run(ctx, []string{"-config", cfg}, logs, func(string) { close(started) })
	}()
	select {
	case <-started:
	case err := <-errc:
		cancel()
		errcOut = closedErr(err)
	case <-time.After(30 * time.Second):
		cancel()
		t.Fatalf("timeout\n%s", logs)
	}
	return logs, errcOut, cancel
}

func closedErr(err error) <-chan error {
	c := make(chan error, 1)
	c <- err
	return c
}

func stopDaemon(t *testing.T, errc <-chan error, cancel context.CancelFunc) error {
	t.Helper()
	cancel()
	select {
	case err := <-errc:
		return err
	case <-time.After(15 * time.Second):
		t.Fatal("postkeepd did not stop")
		return nil
	}
}

func TestPostgresDaemonStartsAndMigrates(t *testing.T) {
	dsn := freshPGDatabase(t)
	logs, errc, cancel := startPGDaemon(t, dsn, "")
	if err := stopDaemon(t, errc, cancel); err != nil {
		t.Fatalf("run: %v\n%s", err, logs)
	}
	out := logs.String()
	for _, want := range []string{`"driver":"postgres"`, `"schema":"postkeep"`, "database.url is set; ignoring db", "postkeepd listening"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in logs:\n%s", want, out)
		}
	}
	if strings.Contains(out, `"db":"ignored.db"`) {
		t.Errorf("listening log shows the ignored db:\n%s", out)
	}
	st, err := postgres.CheckSchemaVersion(context.Background(), dsn, postgres.Options{})
	if err != nil || !st.UpToDate() {
		t.Fatalf("schema after start: %+v, %v", st, err)
	}
}

func TestPostgresStartupSchemaVersionCheck(t *testing.T) {
	t.Run("behind refuses", func(t *testing.T) {
		dsn := freshPGDatabase(t)
		logs, errc, cancel := startPGDaemon(t, dsn, "  migrate: false\n")
		err := stopDaemon(t, errc, cancel)
		if err == nil || !strings.Contains(err.Error(), `run "postkeepd migrate up" or set database.migrate=true`) {
			t.Fatalf("err = %v, want the D6 pending message\n%s", err, logs)
		}
		if !errors.Is(err, postgres.ErrMigrationsPending) {
			t.Fatalf("err = %v, want wrapped ErrMigrationsPending", err)
		}
		if !strings.Contains(err.Error(), "database schema is at version 0, this postkeepd needs 2;") {
			t.Fatalf("err = %v, want current 0 and wanted 2", err)
		}
	})
	t.Run("equal continues", func(t *testing.T) {
		dsn := freshPGDatabase(t)
		if _, err := postgres.Migrate(context.Background(), dsn, postgres.Options{}); err != nil {
			t.Fatal(err)
		}
		logs, errc, cancel := startPGDaemon(t, dsn, "  migrate: false\n")
		if err := stopDaemon(t, errc, cancel); err != nil {
			t.Fatalf("run: %v\n%s", err, logs)
		}
	})
	t.Run("ahead warns and continues", func(t *testing.T) {
		dsn := freshPGDatabase(t)
		if _, err := postgres.Migrate(context.Background(), dsn, postgres.Options{}); err != nil {
			t.Fatal(err)
		}
		pgExec(t, dsn, "INSERT INTO postkeep.schema_migrations (version, name, applied_at) VALUES (999, 'future', 0)")
		logs, errc, cancel := startPGDaemon(t, dsn, "  migrate: false\n")
		if err := stopDaemon(t, errc, cancel); err != nil {
			t.Fatalf("run: %v\n%s", err, logs)
		}
		// postkeepd no longer logs its own ahead warning; the library logs it
		// once through the global zerolog logger, which writes to os.Stderr,
		// not to the captured log buffer. Only assert no duplicate here.
		if strings.Contains(logs.String(), "database schema is newer than this postkeepd knows") {
			t.Fatalf("postkeepd logged its own duplicate ahead warning:\n%s", logs)
		}
	})
}

func TestPostgresConnectRetryGivesUp(t *testing.T) {
	pgTestServer(t)
	prev := connectRetry
	clk := time.Unix(0, 0)
	connectRetry = retryPolicy{
		window:  3 * time.Second,
		initial: time.Second,
		max:     time.Second,
		now:     func() time.Time { return clk },
		sleep: func(ctx context.Context, d time.Duration) error {
			clk = clk.Add(d)
			return nil
		},
	}
	t.Cleanup(func() { connectRetry = prev })
	dsn := "postgres://u:" + dbSecret + "@127.0.0.1:1/db?sslmode=disable"
	logs, errc, cancel := startPGDaemon(t, dsn, "")
	err := stopDaemon(t, errc, cancel)
	if err == nil || !strings.Contains(err.Error(), "not reachable") {
		t.Fatalf("err = %v\n%s", err, logs)
	}
	if strings.Contains(err.Error(), dbSecret) || strings.Contains(logs.String(), dbSecret) {
		t.Fatalf("password leaked: %v\n%s", err, logs)
	}
	if !strings.Contains(logs.String(), "retrying") {
		t.Fatalf("no retry warning:\n%s", logs)
	}
}
