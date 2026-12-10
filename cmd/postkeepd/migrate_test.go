package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rs/zerolog"
)

// fakeMigrator records what "postkeepd migrate" asked of the Postgres side.
type fakeMigrator struct {
	report    migrateReport
	state     schemaState
	upErr     error
	statusErr error
	upCalls   int
	statCalls int
	closed    bool
}

func (f *fakeMigrator) up(context.Context) (migrateReport, error) {
	f.upCalls++
	return f.report, f.upErr
}

func (f *fakeMigrator) status(context.Context) (schemaState, error) {
	f.statCalls++
	return f.state, f.statusErr
}

func (f *fakeMigrator) close() { f.closed = true }

// clearMigrateEnv removes every POSTKEEP_* variable the migrate command
// reads, so a developer's environment cannot change a test.
func clearMigrateEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"POSTKEEP_CONFIG", "POSTKEEP_DB", "POSTKEEP_LOG_LEVEL",
		"POSTKEEP_DATABASE_URL", "POSTKEEP_DATABASE_URL_FILE",
		"POSTKEEP_DATABASE_MIGRATE_URL", "POSTKEEP_DATABASE_MIGRATE_URL_FILE",
		"POSTKEEP_DATABASE_SCHEMA", "POSTKEEP_DATABASE_MAX_CONNS",
	} {
		t.Setenv(k, "")
	}
}

type migrateRun struct {
	stdout, stderr string
	err            error
	fake           *fakeMigrator
	opened         int
	gotTarget      databaseTarget
	gotCfg         Config
}

func runMigrateWith(t *testing.T, fake *fakeMigrator, hasPostgres bool, args ...string) migrateRun {
	t.Helper()
	var out migrateRun
	out.fake = fake
	mc := migrateCommand{
		hasPostgres: hasPostgres,
		open: func(_ context.Context, _ zerolog.Logger, cfg Config, target databaseTarget) (migrator, error) {
			out.opened++
			out.gotTarget = target
			out.gotCfg = cfg
			return fake, nil
		},
	}
	var stdout, stderr bytes.Buffer
	out.err = mc.run(context.Background(), args, &stdout, &stderr)
	out.stdout, out.stderr = stdout.String(), stderr.String()
	return out
}

const pgURL = "postgres://owner:" + dbSecret + "@db.example.com:5432/app?sslmode=verify-full"

func TestMigrateActions(t *testing.T) {
	applied := []migrationInfo{{1, "init"}, {2, "events_duplicates"}}
	tests := []struct {
		name       string
		args       []string
		fake       fakeMigrator
		wantUp     int
		wantStat   int
		wantCode   int // 0, or the exit status of the returned error
		wantStdout []string
		notStdout  []string
	}{
		{
			name:       "up is the default",
			fake:       fakeMigrator{report: migrateReport{Schema: "postkeep", Applied: applied}},
			wantUp:     1,
			wantStdout: []string{"applied migration 1 init\n", "applied migration 2 events_duplicates\n", "schema postkeep: applied 2 migrations\n"},
		},
		{
			name:       "explicit up with one migration",
			args:       []string{"up"},
			fake:       fakeMigrator{report: migrateReport{Schema: "postkeep", Applied: applied[1:]}},
			wantUp:     1,
			wantStdout: []string{"applied migration 2 events_duplicates\n", "schema postkeep: applied 1 migration\n"},
		},
		{
			name:       "up when current is idempotent",
			args:       []string{"up"},
			fake:       fakeMigrator{report: migrateReport{Schema: "app_pk"}},
			wantUp:     1,
			wantStdout: []string{"schema app_pk is up to date\n"},
			notStdout:  []string{"applied"},
		},
		{
			name:       "status current exits 0",
			args:       []string{"status"},
			fake:       fakeMigrator{state: schemaState{Schema: "postkeep", SchemaExists: true, Current: 2, Latest: 2}},
			wantStat:   1,
			wantStdout: []string{"applied version: 2\n", "latest version:  2\n", "status:          current\n"},
			notStdout:  []string{"pending"},
		},
		{
			name: "status pending exits 3",
			args: []string{"status"},
			fake: fakeMigrator{state: schemaState{
				Schema: "postkeep", SchemaExists: true, Current: 1, Latest: 2, Pending: applied[1:],
			}},
			wantStat:   1,
			wantCode:   exitPending,
			wantStdout: []string{"applied version: 1\n", "latest version:  2\n", "1 pending", "pending 2 events_duplicates\n", `postkeepd migrate up`},
		},
		{
			name: "status with no schema exits 3",
			args: []string{"status"},
			fake: fakeMigrator{state: schemaState{
				Schema: "postkeep", Latest: 2, Pending: applied,
			}},
			wantStat:   1,
			wantCode:   exitPending,
			wantStdout: []string{"postkeep (does not exist)", "applied version: 0\n", "pending 1 init\n", "pending 2 events_duplicates\n"},
		},
		{
			name:       "flags after the action",
			args:       []string{"status", "-config", ""},
			fake:       fakeMigrator{state: schemaState{Schema: "postkeep", SchemaExists: true, Current: 2, Latest: 2}},
			wantStat:   1,
			wantStdout: []string{"status:          current\n"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearMigrateEnv(t)
			t.Setenv("POSTKEEP_DATABASE_URL", pgURL)
			fake := tt.fake
			got := runMigrateWith(t, &fake, true, tt.args...)
			code := 0
			if got.err != nil {
				var ee *exitError
				if !errors.As(got.err, &ee) {
					t.Fatalf("err = %v, want an exitError or nil", got.err)
				}
				code = ee.code
				if ee.err != nil {
					t.Fatalf("exitError carries a message %q; status output is on stdout", ee.err)
				}
			}
			if code != tt.wantCode {
				t.Errorf("exit code = %d, want %d", code, tt.wantCode)
			}
			if fake.upCalls != tt.wantUp || fake.statCalls != tt.wantStat {
				t.Errorf("up calls %d, status calls %d; want %d, %d", fake.upCalls, fake.statCalls, tt.wantUp, tt.wantStat)
			}
			if !fake.closed {
				t.Error("migrator was not closed")
			}
			for _, w := range tt.wantStdout {
				if !strings.Contains(got.stdout, w) {
					t.Errorf("stdout missing %q:\n%s", w, got.stdout)
				}
			}
			for _, w := range tt.notStdout {
				if strings.Contains(got.stdout, w) {
					t.Errorf("stdout has %q:\n%s", w, got.stdout)
				}
			}
			if strings.Contains(got.stdout+got.stderr, dbSecret) {
				t.Errorf("output leaks the password:\n%s\n%s", got.stdout, got.stderr)
			}
		})
	}
}

func TestMigrateErrorsExitOne(t *testing.T) {
	tests := []struct {
		name string
		args []string
		fake fakeMigrator
		want string
	}{
		{"up fails", []string{"up"}, fakeMigrator{upErr: errors.New("boom")}, "boom"},
		{"status fails", []string{"status"}, fakeMigrator{statusErr: errors.New("bust")}, "bust"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearMigrateEnv(t)
			t.Setenv("POSTKEEP_DATABASE_URL", pgURL)
			fake := tt.fake
			got := runMigrateWith(t, &fake, true, tt.args...)
			if got.err == nil || !strings.Contains(got.err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", got.err, tt.want)
			}
			var stderr bytes.Buffer
			if code := finish(got.err, &stderr); code != 1 {
				t.Errorf("finish = %d, want 1", code)
			}
			if !strings.Contains(stderr.String(), tt.want) {
				t.Errorf("finish printed %q, want %q", stderr.String(), tt.want)
			}
			if !fake.closed {
				t.Error("migrator was not closed")
			}
		})
	}
}

func TestFinishExitCodes(t *testing.T) {
	tests := []struct {
		name       string
		err        error
		wantCode   int
		wantStderr string
	}{
		{"nil", nil, 0, ""},
		{"plain error", errors.New("bad"), 1, "bad\n"},
		{"pending is silent", &exitError{code: exitPending}, exitPending, ""},
		{"exit error with message", &exitError{code: 4, err: errors.New("custom")}, 4, "custom\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			if got := finish(tt.err, &stderr); got != tt.wantCode {
				t.Errorf("code = %d, want %d", got, tt.wantCode)
			}
			if stderr.String() != tt.wantStderr {
				t.Errorf("stderr = %q, want %q", stderr.String(), tt.wantStderr)
			}
		})
	}
}

func TestMigrateArguments(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string // substring of the error; "" means nil error
	}{
		{"unknown action", []string{"down"}, `unknown command "down" (want up or status)`},
		{"extra argument", []string{"up", "now"}, `unexpected argument "now"`},
		{"unknown flag", []string{"-nope"}, "flag provided but not defined"},
		{"help is not an error", []string{"-h"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearMigrateEnv(t)
			t.Setenv("POSTKEEP_DATABASE_URL", pgURL)
			got := runMigrateWith(t, &fakeMigrator{}, true, tt.args...)
			if tt.want == "" {
				if got.err != nil {
					t.Fatalf("err = %v", got.err)
				}
				if !strings.Contains(got.stderr, "usage: postkeepd migrate") {
					t.Errorf("no usage on stderr:\n%s", got.stderr)
				}
			} else if got.err == nil || !strings.Contains(got.err.Error(), tt.want) {
				t.Fatalf("err = %v, want %q", got.err, tt.want)
			}
			if got.opened != 0 {
				t.Error("opened a connection for a bad command line")
			}
		})
	}
}

func TestMigrateConnectionSelection(t *testing.T) {
	const (
		urlMain    = "postgres://rt:" + dbSecret + "@runtime.example.com/app"
		urlMigrate = "postgres://owner:" + dbSecret + "@owner.example.com/app"
	)
	writeFileIn := func(t *testing.T, name, body string) string {
		t.Helper()
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	tests := []struct {
		name       string
		env        map[string]string
		fileYAML   func(t *testing.T) string // config file body; "" means no -config
		wantURL    string
		wantErr    string
		wantSchema string
	}{
		{
			name:    "database.url from env, no config file",
			env:     map[string]string{"POSTKEEP_DATABASE_URL": urlMain},
			wantURL: urlMain,
		},
		{
			name:    "migrate_url wins over url",
			env:     map[string]string{"POSTKEEP_DATABASE_URL": urlMain, "POSTKEEP_DATABASE_MIGRATE_URL": urlMigrate},
			wantURL: urlMigrate,
		},
		{
			name: "migrate_url_file wins over url and url_file is not read",
			env: map[string]string{
				"POSTKEEP_DATABASE_URL_FILE": "/does/not/exist",
			},
			fileYAML: func(t *testing.T) string {
				return "database:\n  migrate_url_file: " + writeFileIn(t, "m", urlMigrate+"\n") + "\n"
			},
			wantURL: urlMigrate,
		},
		{
			name: "url_file without migrate_url",
			fileYAML: func(t *testing.T) string {
				return "database:\n  url_file: " + writeFileIn(t, "u", urlMain+"\n") + "\n"
			},
			wantURL: urlMain,
		},
		{
			name:    "migrate_url from a config file, other sections absent",
			env:     map[string]string{"POSTKEEP_CONFIG": "SET"},
			wantURL: urlMigrate,
			fileYAML: func(t *testing.T) string {
				return "database:\n  migrate_url: " + urlMigrate + "\n  schema: app_pk\n"
			},
			wantSchema: "app_pk",
		},
		{
			name:       "schema from env",
			env:        map[string]string{"POSTKEEP_DATABASE_URL": urlMain, "POSTKEEP_DATABASE_SCHEMA": "other"},
			wantURL:    urlMain,
			wantSchema: "other",
		},
		{
			name:    "migrate_url and migrate_url_file together",
			env:     map[string]string{"POSTKEEP_DATABASE_MIGRATE_URL": urlMigrate},
			wantErr: "database.migrate_url_file: set database.migrate_url or database.migrate_url_file, not both",
			fileYAML: func(t *testing.T) string {
				return "database:\n  migrate_url_file: " + writeFileIn(t, "m", urlMigrate) + "\n"
			},
		},
		{
			name:    "missing migrate_url_file",
			env:     map[string]string{"POSTKEEP_DATABASE_MIGRATE_URL_FILE": "/does/not/exist"},
			wantErr: "database.migrate_url_file: read URL file",
		},
		{
			name: "empty migrate_url_file",
			fileYAML: func(t *testing.T) string {
				return "database:\n  migrate_url_file: " + writeFileIn(t, "m", "\n") + "\n"
			},
			wantErr: "database.migrate_url_file: ",
		},
		{
			name:    "url and url_file together still refused",
			env:     map[string]string{"POSTKEEP_DATABASE_URL": urlMain},
			wantErr: "database.url_file: set database.url or database.url_file, not both",
			fileYAML: func(t *testing.T) string {
				return "database:\n  url_file: " + writeFileIn(t, "u", urlMain) + "\n"
			},
		},
		{
			name:    "unsupported scheme never echoes the value",
			env:     map[string]string{"POSTKEEP_DATABASE_MIGRATE_URL": "mysql://u:" + dbSecret + "@h/db"},
			wantErr: "accepted schemes",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearMigrateEnv(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			var args []string
			if tt.fileYAML != nil {
				p := writeFileIn(t, "c.yaml", tt.fileYAML(t))
				if tt.env["POSTKEEP_CONFIG"] == "SET" {
					t.Setenv("POSTKEEP_CONFIG", p) // the -config default
				} else {
					args = []string{"-config", p}
				}
			}
			got := runMigrateWith(t, &fakeMigrator{state: schemaState{SchemaExists: true}}, true, append(args, "status")...)
			if tt.wantErr != "" {
				if got.err == nil || !strings.Contains(got.err.Error(), tt.wantErr) {
					t.Fatalf("err = %v, want %q", got.err, tt.wantErr)
				}
				if strings.Contains(got.err.Error(), dbSecret) {
					t.Fatalf("error leaks the password: %v", got.err)
				}
				if got.opened != 0 {
					t.Error("opened a connection despite the error")
				}
				return
			}
			if got.err != nil {
				t.Fatalf("err = %v", got.err)
			}
			if got.gotTarget.kind != driverPostgres || got.gotTarget.postgresURL != tt.wantURL {
				t.Errorf("target = %+v, want the Postgres URL %q", got.gotTarget, tt.wantURL)
			}
			if got.gotCfg.Database.Schema != tt.wantSchema {
				t.Errorf("schema = %q, want %q", got.gotCfg.Database.Schema, tt.wantSchema)
			}
			if strings.Contains(got.stdout+got.stderr, dbSecret) {
				t.Errorf("output leaks the password:\n%s\n%s", got.stdout, got.stderr)
			}
		})
	}
}

func TestMigrateRefusesSQLite(t *testing.T) {
	tests := []struct {
		name     string
		env      map[string]string
		fileYAML string
		want     error
		wantMsg  string
	}{
		// Nothing configured: the default db (postkeep.db) is not a choice the
		// user made, so say which setting is missing (PR 98 review 164).
		{name: "nothing set", want: errMigrateNoDatabase, wantMsg: "no database.url or database.migrate_url set"},
		{name: "db set to the default", env: map[string]string{"POSTKEEP_DB": "postkeep.db"}, want: errMigrateNoDatabase, wantMsg: "no database.url or database.migrate_url set"},
		{name: "config file without a database", fileYAML: "log_level: info\n", want: errMigrateNoDatabase, wantMsg: "no database.url or database.migrate_url set"},
		{name: "db file", env: map[string]string{"POSTKEEP_DB": "x.db"}, want: errMigrateSQLite, wantMsg: "which migrates on start"},
		{name: "sqlite url", env: map[string]string{"POSTKEEP_DATABASE_URL": "sqlite:x.db"}, want: errMigrateSQLite, wantMsg: "which migrates on start"},
		{name: "sqlite url naming the default file", env: map[string]string{"POSTKEEP_DATABASE_URL": "sqlite:postkeep.db"}, want: errMigrateSQLite, wantMsg: "which migrates on start"},
		{name: "sqlite migrate_url", env: map[string]string{"POSTKEEP_DATABASE_URL": pgURL, "POSTKEEP_DATABASE_MIGRATE_URL": "sqlite:x.db"}, want: errMigrateSQLite, wantMsg: "which migrates on start"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clearMigrateEnv(t)
			for k, v := range tt.env {
				t.Setenv(k, v)
			}
			var args []string
			if tt.fileYAML != "" {
				args = append(args, "-config", writeConfig(t, "c.yaml", tt.fileYAML))
			}
			for _, action := range []string{"up", "status"} {
				got := runMigrateWith(t, &fakeMigrator{}, true, append(args, action)...)
				if !errors.Is(got.err, tt.want) {
					t.Fatalf("%s: err = %v, want %v", action, got.err, tt.want)
				}
				if !strings.Contains(got.err.Error(), tt.wantMsg) {
					t.Errorf("%s: message does not contain %q: %v", action, tt.wantMsg, got.err)
				}
				if got.opened != 0 {
					t.Errorf("%s: opened a store", action)
				}
				var stderr bytes.Buffer
				if code := finish(got.err, &stderr); code != 1 {
					t.Errorf("%s: exit code %d, want 1", action, code)
				}
			}
		})
	}
}

func TestMigrateSchemaAheadWordingIsShared(t *testing.T) {
	// "migrate up" and "migrate status" use the same plain-language wording
	// for a schema newer than this binary (PR 98 review 164).
	lib := errors.New("migrate: database at version 999: migrate: database has unknown newer version")
	for _, action := range []string{"up", "status"} {
		got := migrateSchemaAheadError(action, lib).Error()
		want := "postkeepd: migrate " + action + ": the database schema is newer than this postkeepd knows; run a newer postkeepd: " + lib.Error()
		if got != want {
			t.Errorf("%s: %q, want %q", action, got, want)
		}
		if !errors.Is(migrateSchemaAheadError(action, lib), lib) {
			t.Errorf("%s: does not wrap the library error", action)
		}
	}
}

func TestMigrateWithoutPostgresSupportIsD3(t *testing.T) {
	clearMigrateEnv(t)
	t.Setenv("POSTKEEP_DATABASE_URL", pgURL)
	got := runMigrateWith(t, &fakeMigrator{}, false, "up")
	if !errors.Is(got.err, errNoPostgresSupport) {
		t.Fatalf("err = %v, want the D3 error", got.err)
	}
	if got.opened != 0 || got.stdout != "" {
		t.Errorf("opened %d, stdout %q", got.opened, got.stdout)
	}
	if strings.Contains(got.err.Error()+got.stderr, dbSecret) || strings.Contains(got.stderr, "postgres://") {
		t.Errorf("leaks the URL:\n%v\n%s", got.err, got.stderr)
	}
}

func TestMigrateConfigFileMustExistWhenGiven(t *testing.T) {
	clearMigrateEnv(t)
	got := runMigrateWith(t, &fakeMigrator{}, true, "-config", filepath.Join(t.TempDir(), "nope.yaml"))
	if got.err == nil || !strings.Contains(got.err.Error(), "read config") {
		t.Fatalf("err = %v, want a read config error", got.err)
	}
}

func TestDaemonIgnoresMigrateURL(t *testing.T) {
	// The daemon never reads migrate_url or migrate_url_file, even when the
	// file is missing: that is the owner's secret and may not be mounted in
	// the runtime container (ADR-0008 D6).
	clearMigrateEnv(t)
	cfg, err := loadConfig(writeConfig(t, "c.yaml", dbTestHead+"database:\n  migrate_url_file: /does/not/exist\n  migrate_url: \"postgres://owner:"+dbSecret+"@h/db\"\n"))
	if err != nil {
		t.Fatalf("loadConfig: %v", err)
	}
	if cfg.Database.URL != "" {
		t.Errorf("database.url = %q, want empty", cfg.Database.URL)
	}
	target, err := resolveDatabase(cfg)
	if err != nil || target.kind != driverSQLite {
		t.Errorf("target = %+v, %v; want SQLite from db", target, err)
	}
}

func TestDaemonRejectsArguments(t *testing.T) {
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"migrate after flags", []string{"-config", "x.yaml", "migrate", "up"}, `unexpected argument "migrate"`},
		{"typo", []string{"migrat"}, `unexpected argument "migrat"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var stderr bytes.Buffer
			err := run(context.Background(), tt.args, &stderr, func(string) { t.Error("started") })
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "must come first") {
				t.Fatalf("err = %v, want %q and the migrate hint", err, tt.want)
			}
		})
	}
}

func TestExecuteRoutesMigrate(t *testing.T) {
	clearMigrateEnv(t)
	var stdout, stderr bytes.Buffer
	// No database set, so migrate refuses with the SQLite message instead of
	// starting the daemon, which would fail on its missing config.
	err := execute(context.Background(), []string{"migrate", "status"}, &stdout, &stderr)
	if !errors.Is(err, errMigrateNoDatabase) {
		t.Fatalf("err = %v, want errMigrateNoDatabase", err)
	}
	err = execute(context.Background(), []string{"-version"}, &stdout, &stderr)
	if err != nil || !strings.Contains(stderr.String(), "postkeepd ") {
		t.Fatalf("-version: err = %v, stderr %q", err, stderr.String())
	}
}
