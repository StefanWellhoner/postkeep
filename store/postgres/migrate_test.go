package postgres_test

import (
	"context"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/postgres"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

func TestOpenValidation(t *testing.T) {
	pool := &pgxpool.Pool{} // never dialled: validation fails first
	tests := []struct {
		name string
		dsn  string
		opts postgres.Options
	}{
		{"neither DSN nor pool", "", postgres.Options{}},
		{"both DSN and pool", "postgres://localhost/x", postgres.Options{Pool: pool}},
		{"bad DSN", "postgres://%zz", postgres.Options{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db, err := postgres.OpenDB(t.Context(), tt.dsn, tt.opts)
			if err == nil {
				_ = db.Close()
				t.Fatal("OpenDB succeeded, want error")
			}
		})
	}
}

func appliedVersions(t *testing.T, conn interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}) []int64 {
	t.Helper()
	rows, err := conn.Query(t.Context(), "SELECT version FROM postkeep.schema_migrations ORDER BY version")
	if err != nil {
		t.Fatalf("read versions: %v", err)
	}
	vs, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if err != nil {
		t.Fatalf("read versions: %v", err)
	}
	return vs
}

// TestMigrateFromEmpty applies every migration to an empty database, checks
// the objects land in the postkeep schema (and nothing in public), and
// checks that reopening is a no-op.
func TestMigrateFromEmpty(t *testing.T) {
	dsn := emptyDB(t)
	for i := range 2 {
		db, err := postgres.OpenDB(t.Context(), dsn, postgres.Options{})
		if err != nil {
			t.Fatalf("open %d: %v", i, err)
		}
		if got := appliedVersions(t, db.Pool()); !slices.Equal(got, []int64{1, 2}) {
			t.Fatalf("open %d: applied = %v, want [1 2]", i, got)
		}
		var public int
		if err := db.Pool().QueryRow(t.Context(),
			"SELECT count(*) FROM pg_catalog.pg_tables WHERE schemaname = 'public'").Scan(&public); err != nil {
			t.Fatal(err)
		}
		if public != 0 {
			t.Fatalf("open %d: %d tables in public, want 0", i, public)
		}
		_ = db.Close()
	}
}

// TestMigrateConcurrent starts several processes' worth of OpenDB at once
// against one empty database; the advisory lock must serialize them so each
// migration is applied exactly once and none of them fails.
func TestMigrateConcurrent(t *testing.T) {
	dsn := emptyDB(t)
	const n = 4
	var wg sync.WaitGroup
	errs := make([]error, n)
	dbs := make([]*postgres.DB, n)
	for i := range n {
		wg.Go(func() {
			dbs[i], errs[i] = postgres.OpenDB(t.Context(), dsn, postgres.Options{MaxConns: 2})
		})
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil {
			t.Errorf("opener %d: %v", i, errs[i])
			continue
		}
		defer func() { _ = dbs[i].Close() }()
	}
	if t.Failed() {
		return
	}
	if got := appliedVersions(t, dbs[0].Pool()); !slices.Equal(got, []int64{1, 2}) {
		t.Fatalf("applied = %v, want [1 2]", got)
	}
}

// TestOpenLowPrivilegeRole covers the DBA path: a role without CREATE on
// the database can run Postkeep when a DBA pre-created the postkeep schema
// for it, and gets an actionable error when the schema is missing. The role
// has a random password so the test also runs on servers (like CI) that do
// not trust password-less TCP logins.
func TestOpenLowPrivilegeRole(t *testing.T) {
	tests := []struct {
		name      string
		precreate bool
		wantErr   []string // substrings; nil means OpenDB must succeed
	}{
		{name: "schema pre-created", precreate: true},
		{name: "schema missing", wantErr: []string{
			"schema postkeep is missing", "ask a DBA", "AUTHORIZATION", "docs/postgres.md",
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dsn := emptyDB(t)
			role := fmt.Sprintf("pk_owner_%d", pg.seq.Add(1))
			ident := pgx.Identifier{role}.Sanitize()
			password := rand.Text()
			adminExec(t, "CREATE ROLE "+ident+" LOGIN PASSWORD "+pgQuote(password))
			t.Cleanup(func() { adminExec(t, "DROP ROLE IF EXISTS "+ident) })

			setup, err := pgx.Connect(t.Context(), dsn)
			if err != nil {
				t.Fatal(err)
			}
			dbName := setup.Config().Database
			stmts := []string{"REVOKE CREATE ON DATABASE " + pgx.Identifier{dbName}.Sanitize() + " FROM PUBLIC"}
			if tt.precreate {
				stmts = append(stmts, "CREATE SCHEMA postkeep AUTHORIZATION "+ident)
			}
			for _, q := range stmts {
				if _, err := setup.Exec(t.Context(), q); err != nil {
					t.Fatalf("%s: %v", q, err)
				}
			}
			_ = setup.Close(t.Context())
			// Objects the role creates must go before the role can be dropped.
			t.Cleanup(func() {
				adminExec(t, "DROP DATABASE IF EXISTS "+pgx.Identifier{dbName}.Sanitize()+" WITH (FORCE)")
			})

			cfg, err := pgxpool.ParseConfig(dsn)
			if err != nil {
				t.Fatal(err)
			}
			cfg.ConnConfig.User = role
			cfg.ConnConfig.Password = password
			pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			// With the pool shared, OpenDB runs as the low-privilege role.
			db, err := postgres.OpenDB(t.Context(), "", postgres.Options{Pool: pool})
			if tt.wantErr != nil {
				if err == nil {
					_ = db.Close()
					t.Fatal("OpenDB succeeded without CREATE and without the schema")
				}
				var pgErr *pgconn.PgError
				if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
					t.Fatalf("OpenDB error %v does not wrap SQLSTATE 42501", err)
				}
				for _, want := range tt.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("OpenDB error %q lacks %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("OpenDB as schema owner: %v", err)
			}
			defer func() { _ = db.Close() }()
			if got := appliedVersions(t, pool); !slices.Equal(got, []int64{1, 2}) {
				t.Fatalf("applied = %v, want [1 2]", got)
			}
		})
	}
}

// pgQuote quotes s as a SQL string literal (CREATE ROLE takes no parameters).
func pgQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

// TestSharedPoolLeftOpen checks that Close does not close an
// application-owned pool and that nothing the driver did changed the
// pool's session state (search_path stays the server default).
func TestSharedPoolLeftOpen(t *testing.T) {
	dsn := emptyDB(t)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var before string
	if err := pool.QueryRow(t.Context(), "SHOW search_path").Scan(&before); err != nil {
		t.Fatal(err)
	}
	db, err := postgres.OpenDB(t.Context(), "", postgres.Options{Pool: pool})
	if err != nil {
		t.Fatalf("OpenDB: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	var after string
	if err := pool.QueryRow(t.Context(), "SHOW search_path").Scan(&after); err != nil {
		t.Fatalf("pool unusable after Close: %v", err)
	}
	if after != before {
		t.Fatalf("search_path = %q after OpenDB, want %q", after, before)
	}
}

// schemaShape is the logical model both drivers must share: tables with
// their columns' nullability, foreign keys, unique constraints and named
// secondary indexes with their columns.
type schemaShape struct {
	columns map[string]string // "table.column" -> "null" | "not null"
	fks     []string          // "table.col -> table.col on delete X on update Y"
	uniques []string          // "table(col, …)"
	indexes map[string]string // index name -> "table(col, …)"
}

// TestSchemaMatchesSQLite guards ADR-0006 D2: the Postgres schema has the
// same tables, columns, nullability, foreign keys and indexes as the
// current SQLite schema, so a logical change must land in both dialects.
func TestSchemaMatchesSQLite(t *testing.T) {
	db := openFresh(t, postgres.Options{})
	got := postgresShape(t, db.Pool())
	want := sqliteShape(t)

	if !maps.Equal(got.columns, want.columns) {
		t.Errorf("columns differ:\n postgres: %v\n sqlite:   %v", sortedKV(got.columns), sortedKV(want.columns))
	}
	if !slices.Equal(got.fks, want.fks) {
		t.Errorf("foreign keys differ:\n postgres: %v\n sqlite:   %v", got.fks, want.fks)
	}
	if !slices.Equal(got.uniques, want.uniques) {
		t.Errorf("unique constraints differ:\n postgres: %v\n sqlite:   %v", got.uniques, want.uniques)
	}
	if !maps.Equal(got.indexes, want.indexes) {
		t.Errorf("indexes differ:\n postgres: %v\n sqlite:   %v", sortedKV(got.indexes), sortedKV(want.indexes))
	}
}

func sortedKV(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

func postgresShape(t *testing.T, pool *pgxpool.Pool) schemaShape {
	t.Helper()
	ctx := t.Context()
	s := schemaShape{columns: map[string]string{}, indexes: map[string]string{}}
	collect := func(q string, fn func(pgx.Rows) error) {
		t.Helper()
		rows, err := pool.Query(ctx, q)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		defer rows.Close()
		for rows.Next() {
			if err := fn(rows); err != nil {
				t.Fatal(err)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
	collect(`SELECT table_name, column_name, is_nullable FROM information_schema.columns
		WHERE table_schema = 'postkeep' AND table_name <> 'schema_migrations'`, func(r pgx.Rows) error {
		var tbl, col, nullable string
		if err := r.Scan(&tbl, &col, &nullable); err != nil {
			return err
		}
		s.columns[tbl+"."+col] = map[string]string{"YES": "null", "NO": "not null"}[nullable]
		return nil
	})
	action := map[string]string{"a": "NO ACTION", "r": "RESTRICT", "c": "CASCADE", "n": "SET NULL", "d": "SET DEFAULT"}
	collect(`SELECT cl.relname, a.attname, rcl.relname, ra.attname, c.confdeltype::text, c.confupdtype::text
		FROM pg_constraint c
		JOIN pg_class cl ON cl.oid = c.conrelid
		JOIN pg_namespace n ON n.oid = cl.relnamespace
		JOIN pg_class rcl ON rcl.oid = c.confrelid
		JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = c.conkey[1]
		JOIN pg_attribute ra ON ra.attrelid = c.confrelid AND ra.attnum = c.confkey[1]
		WHERE c.contype = 'f' AND n.nspname = 'postkeep'`, func(r pgx.Rows) error {
		var tbl, col, rtbl, rcol, del, upd string
		if err := r.Scan(&tbl, &col, &rtbl, &rcol, &del, &upd); err != nil {
			return err
		}
		s.fks = append(s.fks, fmt.Sprintf("%s.%s -> %s.%s on delete %s on update %s", tbl, col, rtbl, rcol, action[del], action[upd]))
		return nil
	})
	collect(`SELECT cl.relname, array_agg(a.attname::text ORDER BY k.ord)
		FROM pg_constraint c
		JOIN pg_class cl ON cl.oid = c.conrelid
		JOIN pg_namespace n ON n.oid = cl.relnamespace
		CROSS JOIN LATERAL unnest(c.conkey) WITH ORDINALITY AS k(attnum, ord)
		JOIN pg_attribute a ON a.attrelid = c.conrelid AND a.attnum = k.attnum
		WHERE c.contype = 'u' AND n.nspname = 'postkeep'
		GROUP BY c.oid, cl.relname`, func(r pgx.Rows) error {
		var tbl string
		var cols []string
		if err := r.Scan(&tbl, &cols); err != nil {
			return err
		}
		s.uniques = append(s.uniques, tbl+"("+strings.Join(cols, ", ")+")")
		return nil
	})
	// Secondary indexes only: skip primary keys and constraint-backed indexes.
	collect(`SELECT i.relname, t.relname, array_agg(a.attname::text ORDER BY k.ord)
		FROM pg_index x
		JOIN pg_class i ON i.oid = x.indexrelid
		JOIN pg_class t ON t.oid = x.indrelid
		JOIN pg_namespace n ON n.oid = i.relnamespace
		CROSS JOIN LATERAL unnest(x.indkey) WITH ORDINALITY AS k(attnum, ord)
		JOIN pg_attribute a ON a.attrelid = x.indrelid AND a.attnum = k.attnum
		WHERE n.nspname = 'postkeep' AND t.relname <> 'schema_migrations'
		  AND NOT EXISTS (SELECT 1 FROM pg_constraint c WHERE c.conindid = x.indexrelid)
		GROUP BY i.relname, t.relname`, func(r pgx.Rows) error {
		var idx, tbl string
		var cols []string
		if err := r.Scan(&idx, &tbl, &cols); err != nil {
			return err
		}
		s.indexes[idx] = tbl + "(" + strings.Join(cols, ", ") + ")"
		return nil
	})
	sort.Strings(s.fks)
	sort.Strings(s.uniques)
	return s
}

func sqliteShape(t *testing.T) schemaShape {
	t.Helper()
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "shape.db")
	sdb, err := sqlite.OpenDB(ctx, path, sqlite.Options{})
	if err != nil {
		t.Fatalf("sqlite.OpenDB: %v", err)
	}
	if err := sdb.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", path) // registered by store/sqlite's modernc import
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()

	s := schemaShape{columns: map[string]string{}, indexes: map[string]string{}}
	strs := func(q string, args ...any) [][]string {
		t.Helper()
		rows, err := db.QueryContext(ctx, q, args...)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		defer rows.Close()
		cols, _ := rows.Columns()
		var out [][]string
		for rows.Next() {
			vals := make([]sql.NullString, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if err := rows.Scan(ptrs...); err != nil {
				t.Fatal(err)
			}
			row := make([]string, len(cols))
			for i, v := range vals {
				row[i] = v.String
			}
			out = append(out, row)
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, tr := range strs(`SELECT name FROM sqlite_master WHERE type = 'table'
		AND name NOT LIKE 'sqlite_%' AND name <> 'schema_migrations'`) {
		tbl := tr[0]
		// An INTEGER PRIMARY KEY reports notnull = 0 but can never be NULL.
		for _, c := range strs(`SELECT name, ("notnull" OR pk > 0) FROM pragma_table_info(?)`, tbl) {
			s.columns[tbl+"."+c[0]] = map[string]string{"1": "not null", "0": "null"}[c[1]]
		}
		for _, f := range strs(`SELECT "from", "table", "to", on_delete, on_update FROM pragma_foreign_key_list(?)`, tbl) {
			s.fks = append(s.fks, fmt.Sprintf("%s.%s -> %s.%s on delete %s on update %s", tbl, f[0], f[1], f[2], f[3], f[4]))
		}
		for _, ix := range strs(`SELECT name, origin FROM pragma_index_list(?)`, tbl) {
			var cols []string
			for _, c := range strs(`SELECT name FROM pragma_index_info(?) ORDER BY seqno`, ix[0]) {
				cols = append(cols, c[0])
			}
			switch ix[1] {
			case "u":
				s.uniques = append(s.uniques, tbl+"("+strings.Join(cols, ", ")+")")
			case "c":
				s.indexes[ix[0]] = tbl + "(" + strings.Join(cols, ", ") + ")"
			}
		}
	}
	sort.Strings(s.fks)
	sort.Strings(s.uniques)
	return s
}
