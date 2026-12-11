package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/rs/zerolog"
)

// exitPending is the exit status of "postkeepd migrate status" when
// migrations are pending, so it can gate a deploy (ADR-0008 D6). Success is 0
// and every error is 1.
const exitPending = 3

// exitError carries an exit status other than 1. A nil err means the command
// already printed everything and main has nothing to add.
type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string {
	if e.err != nil {
		return e.err.Error()
	}
	return fmt.Sprintf("exit status %d", e.code)
}

func (e *exitError) Unwrap() error { return e.err }

// finish reports err on stderr and returns the process exit status: 0 for no
// error, the exitError's code, or 1.
func finish(err error, stderr io.Writer) int {
	if err == nil {
		return 0
	}
	var ee *exitError
	if errors.As(err, &ee) {
		if ee.err != nil {
			fmt.Fprintln(stderr, ee.err)
		}
		return ee.code
	}
	fmt.Fprintln(stderr, err)
	return 1
}

// migrationInfo names one migration.
type migrationInfo struct {
	Version int64
	Name    string
}

// migrateReport is what "migrate up" did.
type migrateReport struct {
	Schema  string
	Applied []migrationInfo
}

// schemaState is what "migrate status" found.
type schemaState struct {
	Schema       string
	SchemaExists bool
	// Current is the highest applied version, 0 when none.
	Current int64
	// Latest is the highest version this binary knows.
	Latest  int64
	Pending []migrationInfo
}

// migrator runs the Postgres side of "postkeepd migrate". The Postgres
// implementation lives in store_postgres.go (built with -tags postgres), so
// this file, like the rest of the command, links no pgx (ADR-0008 D1).
type migrator interface {
	up(ctx context.Context) (migrateReport, error)
	status(ctx context.Context) (schemaState, error)
	close()
}

// migratorOpener connects a migrator for the resolved Postgres target.
type migratorOpener func(ctx context.Context, log zerolog.Logger, cfg Config, target databaseTarget) (migrator, error)

// migrateCommand is "postkeepd migrate". Its fields are the seams the tests
// replace.
type migrateCommand struct {
	open migratorOpener
	// hasPostgres reports whether this build links Postgres.
	hasPostgres bool
}

// errMigrateSQLite is returned when the database to migrate is SQLite.
var errMigrateSQLite = errors.New(`postkeepd: migrate: the database is SQLite, which migrates on start; "postkeepd migrate" only applies to Postgres (set database.url, or database.migrate_url, to a postgres:// URL)`)

// errMigrateNoDatabase is returned when no database is configured at all:
// neither database.migrate_url nor database.url is set and db is still the
// default SQLite file. Saying "the database is SQLite" there would mislead an
// init container whose URL secret is missing (PR 98 review 164).
var errMigrateNoDatabase = errors.New("postkeepd: migrate: no database.url or database.migrate_url set")

// defaultSQLiteDB is the default of the db setting (see newConfigViper).
const defaultSQLiteDB = "postkeep.db"

// schemaAheadText is the plain-language wording for a database schema that is
// newer than this binary knows, shared by "migrate up" and "migrate status"
// (PR 98 review 164).
const schemaAheadText = "the database schema is newer than this postkeepd knows; run a newer postkeepd"

// migrateSchemaAheadError words an ahead-schema error from "migrate up" or
// "migrate status".
func migrateSchemaAheadError(action string, err error) error {
	return fmt.Errorf("postkeepd: migrate %s: %s: %w", action, schemaAheadText, err)
}

const migrateUsage = `usage: postkeepd migrate [-config path] [up|status]

  up      apply pending Postgres migrations and print each version applied
          (the default; safe to repeat and to run from several pods)
  status  print the applied and newest known versions and any pending
          migrations; exits 0 when current, 3 when migrations are pending
          and 1 on error

The connection is database.migrate_url (POSTKEEP_DATABASE_MIGRATE_URL, or
..._FILE), else database.url. A config file is optional: the environment is
enough. -config defaults to POSTKEEP_CONFIG.
`

// runMigrate runs "postkeepd migrate" with the build's Postgres support.
func runMigrate(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	return migrateCommand{open: openPostgresMigrator, hasPostgres: postgresSupport}.run(ctx, args, stdout, stderr)
}

func (mc migrateCommand) run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("postkeepd migrate", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.Usage = func() { fmt.Fprint(stderr, migrateUsage) }
	cfgPath := fs.String("config", os.Getenv(envPrefix+"_CONFIG"), "path to config file (optional; env POSTKEEP_CONFIG)")
	action, err := parseMigrateArgs(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}

	cfg, source, err := loadMigrateConfig(*cfgPath)
	if err != nil {
		return err
	}
	level, err := zerolog.ParseLevel(cfg.LogLevel)
	if err != nil {
		return fmt.Errorf("postkeepd: log_level: %w", err)
	}
	log := zerolog.New(stderr).Level(level).With().Timestamp().Str("service", "postkeepd").Logger()

	target, err := resolveDatabase(cfg)
	if err != nil {
		return err
	}
	if target.kind != driverPostgres {
		if source == "db" && cfg.DB == defaultSQLiteDB {
			return errMigrateNoDatabase
		}
		return errMigrateSQLite
	}
	if !mc.hasPostgres {
		// D3: before opening anything or logging the URL.
		return errNoPostgresSupport
	}
	log.Info().Str("command", action).Str("url_setting", source).Msg("postkeepd migrate")

	m, err := mc.open(ctx, log, cfg, target)
	if err != nil {
		return err
	}
	defer m.close()

	switch action {
	case "status":
		return runMigrateStatus(ctx, m, stdout)
	default:
		return runMigrateUp(ctx, m, stdout)
	}
}

// parseMigrateArgs parses the flags and the optional action. Flags are
// accepted before and after the action.
func parseMigrateArgs(fs *flag.FlagSet, args []string) (string, error) {
	if err := fs.Parse(args); err != nil {
		return "", err
	}
	action := "up"
	if fs.NArg() > 0 {
		action = fs.Arg(0)
		if err := fs.Parse(fs.Args()[1:]); err != nil {
			return "", err
		}
	}
	if fs.NArg() > 0 {
		return "", fmt.Errorf("postkeepd migrate: unexpected argument %q\n%s", fs.Arg(0), migrateUsage)
	}
	if action != "up" && action != "status" {
		return "", fmt.Errorf("postkeepd migrate: unknown command %q (want up or status)\n%s", action, migrateUsage)
	}
	return action, nil
}

func runMigrateUp(ctx context.Context, m migrator, stdout io.Writer) error {
	rep, err := m.up(ctx)
	if err != nil {
		return err
	}
	for _, a := range rep.Applied {
		fmt.Fprintf(stdout, "applied migration %d %s\n", a.Version, a.Name)
	}
	if len(rep.Applied) == 0 {
		fmt.Fprintf(stdout, "schema %s is up to date\n", rep.Schema)
		return nil
	}
	fmt.Fprintf(stdout, "schema %s: applied %d %s\n", rep.Schema, len(rep.Applied), plural(len(rep.Applied), "migration", "migrations"))
	return nil
}

func runMigrateStatus(ctx context.Context, m migrator, stdout io.Writer) error {
	st, err := m.status(ctx)
	if err != nil {
		return err
	}
	exists := "exists"
	if !st.SchemaExists {
		exists = "does not exist"
	}
	fmt.Fprintf(stdout, "schema:          %s (%s)\n", st.Schema, exists)
	fmt.Fprintf(stdout, "applied version: %d\n", st.Current)
	fmt.Fprintf(stdout, "latest version:  %d\n", st.Latest)
	if len(st.Pending) == 0 && st.SchemaExists {
		fmt.Fprintln(stdout, "status:          current")
		return nil
	}
	fmt.Fprintf(stdout, "status:          %d pending\n", len(st.Pending))
	for _, p := range st.Pending {
		fmt.Fprintf(stdout, "  pending %d %s\n", p.Version, p.Name)
	}
	fmt.Fprintln(stdout, `run "postkeepd migrate up" to apply them`)
	return &exitError{code: exitPending}
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// loadMigrateConfig reads the settings "postkeepd migrate" needs. Unlike
// loadConfig it needs no config file (the environment is enough; path is
// optional) and does not validate the webhook, routing or auth sections, which
// a migrate init container may not carry. It returns a Config whose
// Database.URL is the connection to migrate with, and the setting it came
// from: database.migrate_url (or its file) when set, else database.url (or
// its file), else db. database.url_file is not read when migrate_url is set.
func loadMigrateConfig(path string) (Config, string, error) {
	v := newConfigViper()
	if path != "" {
		v.SetConfigFile(path)
		if err := v.ReadInConfig(); err != nil {
			return Config{}, "", fmt.Errorf("postkeepd: read config: %w", err)
		}
	}
	var cfg Config
	if err := v.Unmarshal(&cfg); err != nil {
		return Config{}, "", fmt.Errorf("postkeepd: parse config: %w", err)
	}
	mu, err := readURLFile("database.migrate_url", cfg.Database.MigrateURL, cfg.Database.MigrateURLFile, errMigrateURLAndURLFile)
	if err != nil {
		return Config{}, "", err
	}
	source := "database.migrate_url"
	if mu != "" {
		cfg.Database.URL = mu
		return cfg, source, nil
	}
	if err := cfg.loadDatabaseURLFile(); err != nil {
		return Config{}, "", err
	}
	if cfg.Database.URL != "" {
		return cfg, "database.url", nil
	}
	return cfg, "db", nil
}
