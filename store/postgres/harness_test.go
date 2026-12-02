package postgres_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/postgres"
)

// The Postgres tests need a server. POSTKEEP_TEST_POSTGRES_URL is a
// postgres:// URL for a role that may CREATE and DROP databases; each test
// gets its own database, created from a migrated template, and drops it
// afterwards. Without the URL the tests skip, unless
// POSTKEEP_REQUIRE_POSTGRES=1 (set in CI), which turns a missing or
// unreachable server into a failure so the required check cannot pass by
// skipping.
const (
	envURL     = "POSTKEEP_TEST_POSTGRES_URL"
	envRequire = "POSTKEEP_REQUIRE_POSTGRES"
)

var pg struct {
	once     sync.Once
	err      error
	base     *url.URL
	mu       sync.Mutex // guards admin
	admin    *pgx.Conn  // runs CREATE/DROP DATABASE
	template string     // migrated template database, "" until created
	seq      atomic.Int64
}

func TestMain(m *testing.M) {
	code := m.Run()
	if pg.admin != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		if pg.template != "" {
			if _, err := pg.admin.Exec(ctx, "DROP DATABASE IF EXISTS "+pgx.Identifier{pg.template}.Sanitize()+" WITH (FORCE)"); err != nil {
				fmt.Fprintf(os.Stderr, "drop template %s: %v\n", pg.template, err)
			}
		}
		_ = pg.admin.Close(ctx)
		cancel()
	}
	os.Exit(code)
}

// requirePG skips (or, with POSTKEEP_REQUIRE_POSTGRES=1, fails) when no
// server is configured, and sets up the admin connection and the migrated
// template database once per test binary.
func requirePG(t *testing.T) {
	t.Helper()
	raw := os.Getenv(envURL)
	if raw == "" {
		if os.Getenv(envRequire) == "1" {
			t.Fatalf("%s is not set but %s=1", envURL, envRequire)
		}
		t.Skipf("set %s to run Postgres tests", envURL)
	}
	pg.once.Do(func() { pg.err = setupPG(raw) })
	if pg.err != nil {
		t.Fatalf("postgres test setup: %v", pg.err)
	}
}

func setupPG(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
		// Never echo the URL: it may carry a password.
		return fmt.Errorf("%s must be a postgres:// URL", envURL)
	}
	pg.base = u
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if pg.admin, err = pgx.Connect(ctx, raw); err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	name := fmt.Sprintf("pk_tpl_%d", os.Getpid())
	if _, err := pg.admin.Exec(ctx, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()+" TEMPLATE template0"); err != nil {
		return fmt.Errorf("create template: %w", err)
	}
	pg.template = name
	db, err := postgres.OpenDB(ctx, dsnFor(name), postgres.Options{MaxConns: 1})
	if err != nil {
		return fmt.Errorf("migrate template: %w", err)
	}
	return db.Close()
}

// dsnFor returns the configured URL pointed at database name.
func dsnFor(name string) string {
	u := *pg.base
	u.Path = "/" + name
	return u.String()
}

// createDB creates a uniquely named database from template (template0 for
// an empty one) and drops it when t finishes.
func createDB(t *testing.T, template string) string {
	t.Helper()
	name := fmt.Sprintf("pk_test_%d_%d", os.Getpid(), pg.seq.Add(1))
	adminExec(t, "CREATE DATABASE "+pgx.Identifier{name}.Sanitize()+" TEMPLATE "+pgx.Identifier{template}.Sanitize())
	t.Cleanup(func() {
		adminExec(t, "DROP DATABASE IF EXISTS "+pgx.Identifier{name}.Sanitize()+" WITH (FORCE)")
	})
	return name
}

func adminExec(t *testing.T, sql string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pg.mu.Lock()
	defer pg.mu.Unlock()
	if _, err := pg.admin.Exec(ctx, sql); err != nil {
		t.Fatalf("admin %q: %v", sql, err)
	}
}

// openFresh returns a store on its own new database cloned from the migrated
// template. It is closed and dropped when t finishes.
func openFresh(t *testing.T, opts postgres.Options) *postgres.DB {
	t.Helper()
	requirePG(t)
	name := createDB(t, pg.template)
	db, err := postgres.OpenDB(t.Context(), dsnFor(name), opts)
	if err != nil {
		t.Fatalf("OpenDB: %v", err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})
	return db
}

// emptyDB returns the DSN of a new database with no Postkeep objects.
func emptyDB(t *testing.T) string {
	t.Helper()
	requirePG(t)
	return dsnFor(createDB(t, "template0"))
}
