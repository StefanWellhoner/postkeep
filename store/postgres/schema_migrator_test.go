package postgres_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"
	"github.com/rs/zerolog/log"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/drivertest"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/postgres"
)

func versionsIn(t *testing.T, conn interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, schema string) []int64 {
	t.Helper()
	rows, err := conn.Query(t.Context(), "SELECT version FROM "+pgx.Identifier{schema}.Sanitize()+".schema_migrations ORDER BY version")
	if err != nil {
		t.Fatalf("read versions in %s: %v", schema, err)
	}
	vs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		t.Fatalf("read versions in %s: %v", schema, err)
	}
	return vs
}

func schemas(t *testing.T, pool *pgxpool.Pool) []string {
	t.Helper()
	rows, err := pool.Query(t.Context(), `SELECT nspname FROM pg_catalog.pg_namespace
		WHERE nspname NOT LIKE 'pg\_%' AND nspname <> 'information_schema' ORDER BY nspname`)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestOpenRejectsInvalidSchema(t *testing.T) {
	for _, name := range []string{"public", "information_schema", "pg_x", "Upper", "a-b"} {
		db, err := postgres.OpenDB(t.Context(), "postgres://localhost/x", postgres.Options{Schema: name})
		if err == nil {
			_ = db.Close()
			t.Errorf("OpenDB with schema %q succeeded, want error", name)
		}
		if _, err := postgres.Migrate(t.Context(), "postgres://localhost/x", postgres.Options{Schema: name}); err == nil {
			t.Errorf("Migrate with schema %q succeeded, want error", name)
		}
	}
}

// TestNonDefaultSchema migrates and uses a schema other than postkeep, and
// checks that nothing lands in a schema named postkeep.
func TestNonDefaultSchema(t *testing.T) {
	dsn := emptyDB(t)
	const schema = "app_pk"
	db, err := postgres.OpenDB(t.Context(), dsn, postgres.Options{Schema: schema})
	if err != nil {
		t.Fatalf("OpenDB: %v", err)
	}
	defer func() { _ = db.Close() }()
	if got := versionsIn(t, db.Pool(), schema); !slices.Equal(got, []int64{1, 2}) {
		t.Fatalf("applied in %s = %v, want [1 2]", schema, got)
	}
	if got := schemas(t, db.Pool()); !slices.Equal(got, []string{schema, "public"}) {
		t.Fatalf("schemas = %v, want [%s public]", got, schema)
	}
	if _, err := db.EnqueueJob(t.Context(), store.NewJob{Queue: "q", Kind: "k"}); err != nil {
		t.Fatalf("EnqueueJob: %v", err)
	}
	var n int
	if err := db.Pool().QueryRow(t.Context(), "SELECT count(*) FROM app_pk.jobs").Scan(&n); err != nil || n != 1 {
		t.Fatalf("app_pk.jobs count = %d, err %v", n, err)
	}
	// BindTx (EnqueueTx) goes through the same wrapper.
	tx, err := db.Pool().Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.BindTx(tx).EnqueueJob(t.Context(), store.NewJob{Queue: "q", Kind: "bound"}); err != nil {
		t.Fatalf("BindTx EnqueueJob: %v", err)
	}
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := db.Pool().QueryRow(t.Context(), "SELECT count(*) FROM app_pk.jobs").Scan(&n); err != nil || n != 2 {
		t.Fatalf("app_pk.jobs count after BindTx = %d, err %v", n, err)
	}
}

// TestNonDefaultSchemaReservedWord uses a schema named like a reserved word.
func TestNonDefaultSchemaReservedWord(t *testing.T) {
	dsn := emptyDB(t)
	db, err := postgres.OpenDB(t.Context(), dsn, postgres.Options{Schema: "user"})
	if err != nil {
		t.Fatalf("OpenDB: %v", err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.EnqueueJob(t.Context(), store.NewJob{Queue: "q", Kind: "k"}); err != nil {
		t.Fatalf("EnqueueJob: %v", err)
	}
}

// TestDriverSuiteNonDefaultSchema runs the shared conformance suite in a
// non-default schema.
func TestDriverSuiteNonDefaultSchema(t *testing.T) {
	drivertest.Run(t, func(t *testing.T) (store.Store, func()) {
		requirePG(t)
		name := createDB(t, "template0")
		db, err := postgres.OpenDB(t.Context(), dsnFor(name), postgres.Options{Schema: "pk_alt"})
		if err != nil {
			t.Fatalf("OpenDB: %v", err)
		}
		return db, func() { _ = db.Close() }
	})
}

// TestTwoSchemasInOneDatabase checks that two Postkeep schemas in one
// database are independent: each has its own tables and migration records.
func TestTwoSchemasInOneDatabase(t *testing.T) {
	dsn := emptyDB(t)
	a, err := postgres.OpenDB(t.Context(), dsn, postgres.Options{Schema: "pk_a"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = a.Close() }()
	b, err := postgres.OpenDB(t.Context(), dsn, postgres.Options{Schema: "pk_b"})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = b.Close() }()
	if _, err := a.EnqueueJob(t.Context(), store.NewJob{Queue: "q", Kind: "a"}); err != nil {
		t.Fatal(err)
	}
	jobs, err := b.ClaimJobs(t.Context(), store.ClaimOpts{Queue: "q", WorkerID: "w", Limit: 10, Lease: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	if len(jobs) != 0 {
		t.Fatalf("pk_b claimed %d jobs enqueued in pk_a", len(jobs))
	}
}

// TestMigrateConcurrentEmpty runs eight migrators at once on an empty
// database. All must succeed and each migration, including the schema
// bootstrap, is applied once.
func TestMigrateConcurrentEmpty(t *testing.T) {
	for _, schema := range []string{"", "app_pk"} {
		t.Run("schema="+schema, func(t *testing.T) {
			dsn := emptyDB(t)
			const n = 8
			var wg sync.WaitGroup
			reports := make([]postgres.MigrationReport, n)
			errs := make([]error, n)
			start := make(chan struct{})
			for i := range n {
				wg.Go(func() {
					<-start
					reports[i], errs[i] = postgres.Migrate(t.Context(), dsn, postgres.Options{Schema: schema})
				})
			}
			close(start)
			wg.Wait()
			total := 0
			for i := range n {
				if errs[i] != nil {
					t.Errorf("migrator %d: %v", i, errs[i])
				}
				total += len(reports[i].Applied)
			}
			if total != 2 {
				t.Errorf("migrations reported applied across runs = %d, want 2", total)
			}
			conn, err := pgx.Connect(t.Context(), dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = conn.Close(context.Background()) }()
			want := schema
			if want == "" {
				want = postgres.DefaultSchema
			}
			if got := versionsIn(t, conn, want); !slices.Equal(got, []int64{1, 2}) {
				t.Fatalf("versions = %v, want [1 2]", got)
			}
		})
	}
}

// TestMigrationLockTimeout holds the migration lock from another session and
// checks that Migrate fails at the lock timeout instead of hanging.
func TestMigrationLockTimeout(t *testing.T) {
	dsn := emptyDB(t)
	holder, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = holder.Close(context.Background()) }()
	if _, err := holder.Exec(t.Context(), "SELECT pg_advisory_lock($1)", int64(0x706b6d6967726174)); err != nil {
		t.Fatal(err)
	}
	defer postgres.SetLockTimeout("2s")()
	start := time.Now()
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	_, err = postgres.Migrate(ctx, dsn, postgres.Options{})
	if err == nil {
		t.Fatal("Migrate succeeded while the lock was held")
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("Migrate error %v, want lock timeout (55P03)", err)
	}
	if el := time.Since(start); el < 1500*time.Millisecond || el > 15*time.Second {
		t.Errorf("Migrate failed after %s, want about 2s", el)
	}
}

// TestMigrationStatus covers an empty database, a migrated one, and
// SkipMigrate.
func TestMigrationStatus(t *testing.T) {
	dsn := emptyDB(t)
	st, err := postgres.MigrationStatus(t.Context(), dsn, postgres.Options{Schema: "app_pk"})
	if err != nil {
		t.Fatal(err)
	}
	if st.SchemaExists || st.Current != 0 || st.Latest != 2 || len(st.Pending) != 2 || st.UpToDate() {
		t.Fatalf("empty status = %+v", st)
	}
	rep, err := postgres.Migrate(t.Context(), dsn, postgres.Options{Schema: "app_pk"})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Applied) != 2 || rep.Schema != "app_pk" {
		t.Fatalf("migrate report = %+v", rep)
	}
	st, err = postgres.MigrationStatus(t.Context(), dsn, postgres.Options{Schema: "app_pk"})
	if err != nil {
		t.Fatal(err)
	}
	if !st.UpToDate() || st.Current != 2 || len(st.Pending) != 0 {
		t.Fatalf("migrated status = %+v", st)
	}
	rep, err = postgres.Migrate(t.Context(), dsn, postgres.Options{Schema: "app_pk"})
	if err != nil || len(rep.Applied) != 0 {
		t.Fatalf("second migrate = %+v, %v; want nothing applied", rep, err)
	}
}

// TestSkipMigrateEmpty checks that OpenDB with SkipMigrate runs no DDL. An
// empty database is behind this binary, so the open is refused with
// ErrMigrationsPending.
func TestSkipMigrateEmpty(t *testing.T) {
	dsn := emptyDB(t)
	db, err := postgres.OpenDB(t.Context(), dsn, postgres.Options{SkipMigrate: true})
	if err == nil {
		_ = db.Close()
		t.Fatal("OpenDB SkipMigrate succeeded on an empty database")
	}
	if !errors.Is(err, postgres.ErrMigrationsPending) {
		t.Fatalf("OpenDB SkipMigrate error = %v, want ErrMigrationsPending", err)
	}
	conn, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var n int
	if err := conn.QueryRow(t.Context(), `SELECT count(*) FROM pg_catalog.pg_namespace
		WHERE nspname NOT LIKE 'pg\_%' AND nspname NOT IN ('information_schema', 'public')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("%d non-default schemas exist: SkipMigrate created a schema", n)
	}
}

// roleDSN returns a DSN for dsn's database as role with password.
func roleDSN(t *testing.T, dsn, role, password string) string {
	t.Helper()
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, password)
	return u.String()
}

// TestRuntimeRoleWithoutCreate runs the D7 owner/runtime split with the D7
// grants: the owner migrates with Migrate, then the runtime role, which has
// no CREATE anywhere, opens with SkipMigrate and runs the conformance suite
// and the status helper.
func TestRuntimeRoleWithoutCreate(t *testing.T) {
	for _, schema := range []string{"postkeep", "app_pk"} {
		t.Run("schema="+schema, func(t *testing.T) {
			dsn := emptyDB(t)
			owner := fmt.Sprintf("pk_owner_%d", pg.seq.Add(1))
			app := fmt.Sprintf("pk_app_%d", pg.seq.Add(1))
			ownerPw, appPw := rand.Text(), rand.Text()
			qs := pgx.Identifier{schema}.Sanitize()
			setup, err := pgx.Connect(t.Context(), dsn)
			if err != nil {
				t.Fatal(err)
			}
			dbName := setup.Config().Database
			qd := pgx.Identifier{dbName}.Sanitize()
			for _, q := range []string{
				"CREATE ROLE " + pgx.Identifier{owner}.Sanitize() + " LOGIN PASSWORD " + pgQuote(ownerPw),
				"CREATE ROLE " + pgx.Identifier{app}.Sanitize() + " LOGIN PASSWORD " + pgQuote(appPw),
				"REVOKE CREATE ON DATABASE " + qd + " FROM PUBLIC",
				"REVOKE CREATE ON SCHEMA public FROM PUBLIC",
				"CREATE SCHEMA " + qs + " AUTHORIZATION " + pgx.Identifier{owner}.Sanitize(),
				"GRANT USAGE ON SCHEMA " + qs + " TO " + pgx.Identifier{app}.Sanitize(),
				"ALTER DEFAULT PRIVILEGES FOR ROLE " + pgx.Identifier{owner}.Sanitize() + " IN SCHEMA " + qs +
					" GRANT SELECT, INSERT, UPDATE, DELETE ON TABLES TO " + pgx.Identifier{app}.Sanitize(),
			} {
				if _, err := setup.Exec(t.Context(), q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			_ = setup.Close(t.Context())
			t.Cleanup(func() {
				adminExec(t, "DROP DATABASE IF EXISTS "+qd+" WITH (FORCE)")
				adminExec(t, "DROP ROLE IF EXISTS "+pgx.Identifier{owner}.Sanitize())
				adminExec(t, "DROP ROLE IF EXISTS "+pgx.Identifier{app}.Sanitize())
			})

			ownerDSN := roleDSN(t, dsn, owner, ownerPw)
			rep, err := postgres.Migrate(t.Context(), ownerDSN, postgres.Options{Schema: schema})
			if err != nil {
				t.Fatalf("Migrate as owner: %v", err)
			}
			if len(rep.Applied) != 2 {
				t.Fatalf("owner applied %+v, want 2", rep.Applied)
			}

			appDSN := roleDSN(t, dsn, app, appPw)
			appPool, err := pgxpool.New(t.Context(), appDSN)
			if err != nil {
				t.Fatal(err)
			}
			defer appPool.Close()
			// Sanity: the runtime role really has no CREATE in the schema.
			if _, err := appPool.Exec(t.Context(), "CREATE TABLE "+qs+".nope (id int)"); err == nil {
				t.Fatal("runtime role could CREATE TABLE in the schema")
			}

			st, err := postgres.MigrationStatus(t.Context(), "", postgres.Options{Pool: appPool, Schema: schema})
			if err != nil || !st.UpToDate() {
				t.Fatalf("status as runtime role = %+v, %v", st, err)
			}

			// With migrations on, the runtime role is refused (bootstrap DDL).
			if db, err := postgres.OpenDB(t.Context(), "", postgres.Options{Pool: appPool, Schema: schema}); err == nil {
				_ = db.Close()
				t.Error("OpenDB with migrations on succeeded as the runtime role")
			}

			drivertest.Run(t, func(t *testing.T) (store.Store, func()) {
				db, err := postgres.OpenDB(t.Context(), "", postgres.Options{Pool: appPool, Schema: schema, SkipMigrate: true, DisableListen: true})
				if err != nil {
					t.Fatalf("OpenDB as runtime role: %v", err)
				}
				return db, func() {
					_ = db.Close()
					// Each conformance case shares the database; clear rows.
					for _, tbl := range []string{"job_attempts", "jobs", "events", "queues"} {
						if _, err := appPool.Exec(context.Background(), "DELETE FROM "+qs+"."+tbl); err != nil {
							t.Errorf("clean %s: %v", tbl, err)
						}
					}
				}
			})
		})
	}
}

// TestStatusUnknownNewerVersion: a version table ahead of the binary is an
// error for status and for Migrate.
func TestStatusUnknownNewerVersion(t *testing.T) {
	dsn := emptyDB(t)
	if _, err := postgres.Migrate(t.Context(), dsn, postgres.Options{}); err != nil {
		t.Fatal(err)
	}
	conn, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(t.Context(), "INSERT INTO postkeep.schema_migrations (version, name, applied_at) VALUES (999, 'future', 0)"); err != nil {
		t.Fatal(err)
	}
	if _, err := postgres.MigrationStatus(t.Context(), dsn, postgres.Options{}); !errors.Is(err, postgres.ErrSchemaTooNew) {
		t.Errorf("status error = %v, want ErrUnknownVersion", err)
	}
	if _, err := postgres.Migrate(t.Context(), dsn, postgres.Options{}); !errors.Is(err, postgres.ErrSchemaTooNew) {
		t.Errorf("migrate error = %v, want ErrUnknownVersion", err)
	}
}

// TestSchemasDoNotWakeEachOther checks that the notify channel is per schema:
// a wake-up in one schema of a database does not wake a waiter in another
// schema of the same database, while the same schema does (ADR-0008 D4).
func TestSchemasDoNotWakeEachOther(t *testing.T) {
	dsn := emptyDB(t)
	open := func(schema string) *postgres.DB {
		db, err := postgres.OpenDB(t.Context(), dsn, postgres.Options{Schema: schema})
		if err != nil {
			t.Fatalf("OpenDB %s: %v", schema, err)
		}
		t.Cleanup(func() { _ = db.Close() })
		return db
	}
	waiterA := open("pk_a")
	senderA := open("pk_a")
	senderB := open("pk_b")

	listening := make(chan struct{}, 4)
	defer postgres.SetAfterListen(func() { listening <- struct{}{} })()

	wait := func(d time.Duration) bool {
		ctx, cancel := context.WithTimeout(t.Context(), d)
		defer cancel()
		return waiterA.Wait(ctx) == nil
	}
	// Start the listener.
	go func() { _ = wait(100 * time.Millisecond) }()
	select {
	case <-listening:
	case <-time.After(10 * time.Second):
		t.Fatal("listener never came up")
	}

	woke := make(chan bool, 1)
	go func() { woke <- wait(1500 * time.Millisecond) }()
	time.Sleep(100 * time.Millisecond)
	if err := senderB.Notify(t.Context()); err != nil {
		t.Fatal(err)
	}
	if <-woke {
		t.Fatal("pk_a waiter woke on a pk_b notification")
	}

	go func() { woke <- wait(10 * time.Second) }()
	time.Sleep(100 * time.Millisecond)
	if err := senderA.Notify(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !<-woke {
		t.Fatal("pk_a waiter did not wake on a pk_a notification")
	}
}

// TestSkipMigrateSchemaVersion covers the schema version check OpenDB runs
// with SkipMigrate, and CheckSchemaVersion, which slice 3's postkeepd startup
// check reuses: behind is refused with ErrMigrationsPending, equal opens, and
// ahead opens with a warning so rolling deploys keep working.
func TestSkipMigrateSchemaVersion(t *testing.T) {
	for _, schema := range []string{"postkeep", "app_pk"} {
		t.Run("schema="+schema, func(t *testing.T) {
			qs := pgx.Identifier{schema}.Sanitize()
			tests := []struct {
				name    string
				setup   func(t *testing.T, dsn string) // prepares the database
				pending bool                           // want ErrMigrationsPending
				ahead   bool                           // want the ahead warning
			}{
				{
					name:    "behind: empty database",
					setup:   func(t *testing.T, dsn string) {},
					pending: true,
				},
				{
					name: "behind: schema exists without a version table",
					setup: func(t *testing.T, dsn string) {
						execSQL(t, dsn, "CREATE SCHEMA "+qs)
					},
					pending: true,
				},
				{
					name: "behind: a migration not recorded",
					setup: func(t *testing.T, dsn string) {
						if _, err := postgres.Migrate(t.Context(), dsn, postgres.Options{Schema: schema}); err != nil {
							t.Fatal(err)
						}
						// Forget the newest version, so the recorded version is 1.
						execSQL(t, dsn, "DELETE FROM "+qs+".schema_migrations WHERE version = 2")
					},
					pending: true,
				},
				{
					name: "equal: fully migrated",
					setup: func(t *testing.T, dsn string) {
						if _, err := postgres.Migrate(t.Context(), dsn, postgres.Options{Schema: schema}); err != nil {
							t.Fatal(err)
						}
					},
				},
				{
					name: "ahead: newer version recorded",
					setup: func(t *testing.T, dsn string) {
						if _, err := postgres.Migrate(t.Context(), dsn, postgres.Options{Schema: schema}); err != nil {
							t.Fatal(err)
						}
						execSQL(t, dsn, "INSERT INTO "+qs+".schema_migrations (version, name, applied_at) VALUES (999, 'future', 0)")
					},
					ahead: true,
				},
			}
			for _, tt := range tests {
				t.Run(tt.name, func(t *testing.T) {
					dsn := emptyDB(t)
					tt.setup(t, dsn)
					logs := captureGlobalLog(t)

					// CheckSchemaVersion: the reusable check.
					st, err := postgres.CheckSchemaVersion(t.Context(), dsn, postgres.Options{Schema: schema})
					switch {
					case tt.pending:
						if !errors.Is(err, postgres.ErrMigrationsPending) {
							t.Fatalf("CheckSchemaVersion error = %v, want ErrMigrationsPending", err)
						}
					case err != nil:
						t.Fatalf("CheckSchemaVersion: %v", err)
					}
					if st.Ahead() != tt.ahead {
						t.Errorf("CheckSchemaVersion Ahead() = %v, want %v (status %+v)", st.Ahead(), tt.ahead, st)
					}

					// OpenDB with SkipMigrate runs the same check.
					db, err := postgres.OpenDB(t.Context(), dsn, postgres.Options{Schema: schema, SkipMigrate: true, DisableListen: true})
					if db != nil {
						defer func() { _ = db.Close() }()
					}
					switch {
					case tt.pending:
						if !errors.Is(err, postgres.ErrMigrationsPending) {
							t.Fatalf("OpenDB SkipMigrate error = %v, want ErrMigrationsPending", err)
						}
					case err != nil:
						t.Fatalf("OpenDB SkipMigrate: %v", err)
					}
					warned := strings.Contains(logs.String(), "database schema is newer than this binary knows")
					if warned != tt.ahead {
						t.Errorf("ahead warning logged = %v, want %v; logs: %s", warned, tt.ahead, logs.String())
					}
				})
			}
		})
	}
}

// execSQL runs one statement on dsn.
func execSQL(t *testing.T, dsn, sql string) {
	t.Helper()
	conn, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(t.Context(), sql); err != nil {
		t.Fatalf("%s: %v", sql, err)
	}
}

// captureGlobalLog redirects the global zerolog logger to a buffer for the
// test and restores it afterwards.
func captureGlobalLog(t *testing.T) *bytes.Buffer {
	t.Helper()
	prev := log.Logger
	buf := &bytes.Buffer{}
	log.Logger = zerolog.New(buf)
	t.Cleanup(func() { log.Logger = prev })
	return buf
}
