package main

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/rs/zerolog"
)

// DatabaseConfig is the database.* section (ADR-0008 D2, D4, D6). database.url
// (POSTKEEP_DATABASE_URL) is one URL whose scheme picks the driver: postgres
// or postgresql for Postgres, sqlite:<path> or sqlite:///abs/path for SQLite.
// When it is set it wins and db is ignored. db / POSTKEEP_DB stays the SQLite
// file shorthand.
type DatabaseConfig struct {
	// URL is the database URL. After loadConfig it holds the resolved URL,
	// whether it came from url or url_file. It may contain a password, so it
	// is never logged and never echoed in errors.
	URL string `mapstructure:"url"`
	// URLFile is a path whose contents are the URL, with the same rules as a
	// webhook secret_file (PK-95): read once at startup, one trailing newline
	// stripped, empty is an error, and setting both url and url_file is an
	// error.
	URLFile string `mapstructure:"url_file"`
	// Schema is the Postgres schema for every Postkeep object. Empty means
	// "postkeep". Ignored for SQLite.
	Schema string `mapstructure:"schema"`
	// MaxConns caps the Postgres pool. 0 means pool_max_conns from the URL,
	// else 4. Ignored for SQLite.
	MaxConns int32 `mapstructure:"max_conns"`
	// Listen turns the dedicated Postgres LISTEN connection on (default) or
	// off, for transaction-mode poolers. Ignored for SQLite.
	Listen bool `mapstructure:"listen"`
	// Migrate runs Postgres migrations on start (default). Off, postkeepd
	// runs no DDL and checks the schema version instead. With SQLite, off
	// logs a warning and has no effect.
	Migrate bool `mapstructure:"migrate"`
}

// driverKind is the storage driver a database URL selects.
type driverKind int

const (
	driverSQLite driverKind = iota
	driverPostgres
)

func (k driverKind) String() string {
	if k == driverPostgres {
		return "postgres"
	}
	return "sqlite"
}

// databaseTarget is the resolved database: which driver, and where.
type databaseTarget struct {
	kind driverKind
	// sqlitePath is the SQLite file, from db or from a sqlite: URL.
	sqlitePath string
	// postgresURL is the Postgres URL, passed to pgx unchanged except for
	// application_name. Never log it.
	postgresURL string
	// urlWins is set when database.url (or url_file) selected the database
	// and db is ignored.
	urlWins bool
}

var (
	// errURLAndURLFile is returned when database.url and database.url_file
	// are both set.
	errURLAndURLFile = errors.New("set database.url or database.url_file, not both")
	// errEmptyURLFile is returned when database.url_file is empty after
	// stripping one trailing newline and surrounding whitespace.
	errEmptyURLFile = errors.New("database URL file is empty")
	// errUnsupportedDatabaseURL is returned for a database.url that is not a
	// URL or whose scheme is not accepted. It never includes the value.
	errUnsupportedDatabaseURL = errors.New("database.url is not a supported database URL; accepted schemes: postgres, postgresql, sqlite (sqlite:<path> or sqlite:///abs/path)")
	// errEmptySQLiteURL is returned for a sqlite: URL without a path.
	errEmptySQLiteURL = errors.New("database.url: sqlite URL has no path; use sqlite:<path> or sqlite:///abs/path")
)

// errNoPostgresSupport is the ADR-0008 D3 error: the resolved URL selects
// Postgres but this build of postkeepd was built without -tags postgres.
var errNoPostgresSupport = errors.New(`postkeepd: database.url uses Postgres, but this build of postkeepd does not include Postgres support.
Use the official Docker image (gitea.wellhoner.com/stefan.wellhoner/postkeep) or a release binary
(https://gitea.wellhoner.com/stefan.wellhoner/postkeep/releases), or build with:
  go install -tags postgres gitea.wellhoner.com/stefan.wellhoner/postkeep/cmd/postkeepd@latest`)

// trimOneTrailingNewline removes one trailing "\n" or "\r\n", as PK-95's
// secret_file does.
func trimOneTrailingNewline(s string) string {
	if t, ok := strings.CutSuffix(s, "\r\n"); ok {
		return t
	}
	return strings.TrimSuffix(s, "\n")
}

// loadDatabaseURLFile resolves database.url_file into Database.URL.
func (c *Config) loadDatabaseURLFile() error {
	if c.Database.URLFile == "" {
		return nil
	}
	if c.Database.URL != "" {
		return fmt.Errorf("postkeepd: database.url_file: %w", errURLAndURLFile)
	}
	raw, err := os.ReadFile(c.Database.URLFile)
	if err != nil {
		// The *PathError carries the path and the OS reason only.
		return fmt.Errorf("postkeepd: database.url_file: read URL file: %w", err)
	}
	u := trimOneTrailingNewline(string(raw))
	if strings.TrimSpace(u) == "" {
		return fmt.Errorf("postkeepd: database.url_file: %s: %w", c.Database.URLFile, errEmptyURLFile)
	}
	c.Database.URL = u
	return nil
}

// resolveDatabase picks the driver and location from database.url and db
// (ADR-0008 D2). Errors never echo the URL.
func resolveDatabase(cfg Config) (databaseTarget, error) {
	if cfg.Database.URL == "" {
		return databaseTarget{kind: driverSQLite, sqlitePath: cfg.DB}, nil
	}
	raw := cfg.Database.URL
	u, err := url.Parse(raw)
	if err != nil {
		return databaseTarget{}, fmt.Errorf("postkeepd: %w", errUnsupportedDatabaseURL)
	}
	switch strings.ToLower(u.Scheme) {
	case "postgres", "postgresql":
		return databaseTarget{kind: driverPostgres, postgresURL: raw, urlWins: true}, nil
	case "sqlite":
		path, err := sqlitePathFromURL(u)
		if err != nil {
			return databaseTarget{}, err
		}
		return databaseTarget{kind: driverSQLite, sqlitePath: path, urlWins: true}, nil
	default:
		return databaseTarget{}, fmt.Errorf("postkeepd: %w", errUnsupportedDatabaseURL)
	}
}

// sqlitePathFromURL extracts the file path from sqlite:<path> (opaque) or
// sqlite:///abs/path. A sqlite URL with a host (sqlite://host/path) is not an
// accepted form.
func sqlitePathFromURL(u *url.URL) (string, error) {
	if u.Host != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return "", fmt.Errorf("postkeepd: %w", errUnsupportedDatabaseURL)
	}
	path := u.Path
	if u.Opaque != "" {
		p, err := url.PathUnescape(u.Opaque)
		if err != nil {
			return "", fmt.Errorf("postkeepd: %w", errUnsupportedDatabaseURL)
		}
		path = p
	}
	if path == "" {
		return "", errEmptySQLiteURL
	}
	return path, nil
}

// logDatabaseSelection logs that database.url overrides db, without the URL.
func logDatabaseSelection(log zerolog.Logger, t databaseTarget) {
	if t.urlWins {
		log.Info().Str("driver", t.kind.String()).Msg("database.url is set; ignoring db")
	}
}

// redactSecrets removes secrets (the password in the URL, and the URL itself)
// from an error message, so connection errors can be logged safely.
func redactSecrets(msg, rawURL string) string {
	if rawURL == "" {
		return msg
	}
	msg = strings.ReplaceAll(msg, rawURL, "[redacted database URL]")
	for _, pw := range urlPasswords(rawURL) {
		if pw != "" {
			msg = strings.ReplaceAll(msg, pw, "xxxxx")
		}
	}
	return msg
}

// urlPasswords returns the decoded password components of a Postgres URL:
// the userinfo password and the password/sslpassword query parameters.
// Percent-encoded spellings are covered by replacing the whole raw URL.
func urlPasswords(rawURL string) []string {
	var out []string
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil
	}
	if u.User != nil {
		if pw, ok := u.User.Password(); ok {
			out = append(out, pw)
		}
	}
	q := u.Query()
	out = append(out, q["password"]...)
	out = append(out, q["sslpassword"]...)
	return out
}

// redactedError wraps err so its message has secrets removed, while
// errors.Is/As still see err.
type redactedError struct {
	err error
	msg string
}

func (e redactedError) Error() string { return e.msg }
func (e redactedError) Unwrap() error { return e.err }

func redactError(err error, rawURL string) error {
	if err == nil {
		return nil
	}
	msg := redactSecrets(err.Error(), rawURL)
	if msg == err.Error() {
		return err
	}
	return redactedError{err: err, msg: msg}
}
