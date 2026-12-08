package postgres

import (
	"fmt"
	"hash/fnv"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestNormalizeSchema(t *testing.T) {
	long := strings.Repeat("a", MaxSchemaNameBytes)
	tests := []struct {
		in      string
		want    string
		wantErr string
	}{
		{in: "", want: DefaultSchema},
		{in: "postkeep", want: "postkeep"},
		{in: "app_pk", want: "app_pk"},
		{in: "_x9", want: "_x9"},
		{in: long, want: long},
		{in: long + "a", wantErr: "limit is 48"},
		{in: "Public", wantErr: "invalid"},
		{in: "App", wantErr: "invalid"},
		{in: "9abc", wantErr: "invalid"},
		{in: "a-b", wantErr: "invalid"},
		{in: "a b", wantErr: "invalid"},
		{in: `a"b`, wantErr: "invalid"},
		{in: "a.b", wantErr: "invalid"},
		{in: "public", wantErr: "reserved"},
		{in: "information_schema", wantErr: "reserved"},
		{in: "pg_catalog", wantErr: "reserved"},
		{in: "pg_", wantErr: "reserved"},
	}
	for _, tt := range tests {
		got, err := normalizeSchema(tt.in)
		if tt.wantErr != "" {
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Errorf("normalizeSchema(%q) = %q, %v; want error containing %q", tt.in, got, err, tt.wantErr)
			}
			continue
		}
		if err != nil || got != tt.want {
			t.Errorf("normalizeSchema(%q) = %q, %v; want %q", tt.in, got, err, tt.want)
		}
	}
}

func TestLockKeyForSchema(t *testing.T) {
	if got := lockKeyForSchema(DefaultSchema); got != 0x706b6d6967726174 {
		t.Errorf("default lock key = %#x, want 0x706b6d6967726174", got)
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte("app_pk"))
	if got, want := lockKeyForSchema("app_pk"), int64(uint64(0x706b6d6967726174)^h.Sum64()); got != want {
		t.Errorf("app_pk lock key = %#x, want %#x", got, want)
	}
	if lockKeyForSchema("app_pk") == lockKeyForSchema("other") {
		t.Error("different schemas share a lock key")
	}
}

func TestNotifyChannelForSchema(t *testing.T) {
	if got := notifyChannelForSchema(DefaultSchema); got != "postkeep_jobs" {
		t.Errorf("default channel = %q", got)
	}
	if got := notifyChannelForSchema("app_pk"); got != "app_pk_jobs" {
		t.Errorf("app_pk channel = %q", got)
	}
}

func TestRewriteSchemaLexer(t *testing.T) {
	const s = `"app".`
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"qualifier", "SELECT * FROM postkeep.jobs", "SELECT * FROM " + s + "jobs"},
		{"after paren", "REFERENCES postkeep.queues (name)", "REFERENCES " + s + "queues (name)"},
		{"not identifier start", "SELECT xpostkeep.jobs, _postkeep.a, 1postkeep.b", "SELECT xpostkeep.jobs, _postkeep.a, 1postkeep.b"},
		{"no dot", "SELECT postkeep FROM postkeep", "SELECT postkeep FROM postkeep"},
		{"string literal", "SELECT 'postkeep.jobs', 'it''s postkeep.x'", "SELECT 'postkeep.jobs', 'it''s postkeep.x'"},
		{"escape string", `SELECT E'a\' postkeep.x' , postkeep.t`, `SELECT E'a\' postkeep.x' , ` + s + "t"},
		{"quoted identifier", `SELECT "postkeep.jobs", postkeep.t`, `SELECT "postkeep.jobs", ` + s + "t"},
		{"dollar quote", "SELECT $tag$postkeep.x$tag$, $$postkeep.y$$, $1, postkeep.t", "SELECT $tag$postkeep.x$tag$, $$postkeep.y$$, $1, " + s + "t"},
		{"line comment", "-- postkeep.schema_migrations\nSELECT postkeep.t", "-- postkeep.schema_migrations\nSELECT " + s + "t"},
		{"block comment", "/* postkeep.a /* nested postkeep.b */ */ postkeep.t", "/* postkeep.a /* nested postkeep.b */ */ " + s + "t"},
		{"upper case stays", "SELECT POSTKEEP.t", "SELECT POSTKEEP.t"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := rewriteSchema(tt.in, s)
			if got != tt.want {
				t.Errorf("rewriteSchema(%q) =\n%q\nwant\n%q", tt.in, got, tt.want)
			}
		})
	}
}

func TestDefaultSchemaRewriterIsNil(t *testing.T) {
	if rw := newSchemaRewriter(DefaultSchema); rw != nil {
		t.Fatal("default schema has a rewriter, want nil (no-op)")
	}
	var rw *schemaRewriter
	if got := rw.rewrite("SELECT postkeep.jobs"); got != "SELECT postkeep.jobs" {
		t.Errorf("nil rewriter changed SQL: %q", got)
	}
}

var sqlConstRE = regexp.MustCompile("(?s)const \\w+ = `(.*?)`")

// TestRewriteEveryQueryAndMigration rewrites every Postgres query (source and
// sqlc-generated), and migration file to a sentinel schema
// (ADR-0008 D4). It fails when a "postkeep." qualifier is left in code, when
// a string literal or a "postkeep." in a comment changes, or when a file
// that should be qualified has no qualifier at all.
func TestRewriteEveryQueryAndMigration(t *testing.T) {
	const sentinel = "pk_sentinel_schema"
	rw := newSchemaRewriter(sentinel)
	replacement := quoteIdent(sentinel) + "."
	var files []string
	for _, pattern := range []string{"queries/*.sql", "migrations/*.sql"} {
		m, err := filepath.Glob(pattern)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, m...)
	}
	checked := 0
	check := func(name, sql string) {
		t.Helper()
		checked++
		before := scanSchema(sql, replacement)
		out := rw.rewrite(sql)
		if out != before.out {
			t.Errorf("%s: rewriter output differs from scan", name)
		}
		after := scanSchema(out, replacement)
		if after.code != 0 {
			t.Errorf("%s: %d %q qualifier(s) left in code after rewrite:\n%s", name, after.code, defaultQualifier, out)
		}
		if before.code == 0 {
			t.Errorf("%s: no %q qualifier in code; is the file qualified?", name, defaultQualifier)
		}
		if !slices.Equal(before.literals, after.literals) {
			t.Errorf("%s: string literals changed:\nbefore %q\nafter  %q", name, before.literals, after.literals)
		}
		if before.inert != after.inert {
			t.Errorf("%s: %q occurrences in comments or literals changed: %d -> %d", name, defaultQualifier, before.inert, after.inert)
		}
		if got, want := strings.Count(out, replacement), before.code+before.inert-after.inert; got != want {
			t.Errorf("%s: %d replacements %q, want %d", name, got, replacement, want)
		}
	}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		check(f, string(b))
	}
	generated, err := filepath.Glob("*.sql.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range generated {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for i, m := range sqlConstRE.FindAllStringSubmatch(string(b), -1) {
			if !strings.Contains(m[1], defaultQualifier) {
				continue // e.g. pg_notify, which names no table
			}
			check(fmt.Sprintf("%s const %d", f, i), m[1])
		}
	}
	if checked < 30 {
		t.Fatalf("checked %d SQL texts, want at least 30", checked)
	}
	t.Logf("checked %d SQL texts", checked)
}
