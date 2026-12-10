//go:build postgres

package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/postgres"
)

// errInvalidPostgresURL replaces pgx parse errors, which quote the
// (password-redacted) URL.
var errInvalidPostgresURL = errors.New("postkeepd: database.url: cannot parse the Postgres URL (the URL is not shown because it may contain a password)")

// connectRetryWindow is how long postkeepd keeps retrying the first Postgres
// connection (ADR-0008 D2).
const connectRetryWindow = 60 * time.Second

func defaultRetryPolicy() retryPolicy {
	return retryPolicy{
		window:  connectRetryWindow,
		initial: 500 * time.Millisecond,
		max:     5 * time.Second,
		now:     time.Now,
		sleep:   sleepCtx,
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// postgresSupport reports whether this build of postkeepd links the Postgres
// driver (ADR-0008 D1).
const postgresSupport = true

// compiledDrivers lists the drivers in postkeepd -version.
const compiledDrivers = "sqlite, postgres"

// defaultPostgresMaxConns is the pool size when neither database.max_conns
// nor pool_max_conns in the URL is set (ADR-0006, ADR-0008 D2).
const defaultPostgresMaxConns int32 = 4

// postgresApplicationName is set as application_name when the URL does not
// set one, so a DBA can recognise postkeepd in pg_stat_activity.
const postgresApplicationName = "postkeepd"

// connectRetry is the policy for the first Postgres connection. Tests
// shorten it.
var connectRetry = defaultRetryPolicy()

// openPostgresStore connects to Postgres, with the startup connect retry,
// the TLS warning and (when database.migrate is false) the schema version
// check, then opens the store through postkeep.NewPostgres.
func openPostgresStore(ctx context.Context, log zerolog.Logger, cfg Config, target databaseTarget) (*openedStore, error) {
	rawURL := target.postgresURL
	// pgx.ParseConfig keeps pool_* parameters in RuntimeParams; read
	// pool_max_conns before pgxpool.ParseConfig consumes it.
	connCfg, err := pgx.ParseConfig(rawURL)
	if err != nil {
		return nil, errInvalidPostgresURL
	}
	maxConns, err := postgresMaxConns(cfg.Database.MaxConns, connCfg)
	if err != nil {
		return nil, err
	}
	poolCfg, err := pgxpool.ParseConfig(rawURL)
	if err != nil {
		return nil, errInvalidPostgresURL
	}
	poolCfg.MaxConns = maxConns
	info := describePostgres(poolCfg.ConnConfig, rawURL, cfg.Database.Schema)
	if _, ok := poolCfg.ConnConfig.RuntimeParams["application_name"]; !ok {
		poolCfg.ConnConfig.RuntimeParams["application_name"] = postgresApplicationName
	}

	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, fmt.Errorf("postkeepd: open postgres pool: %w", redactError(err, rawURL))
	}
	ok := false
	defer func() {
		if !ok {
			pool.Close()
		}
	}()

	log.Info().Str("driver", "postgres").Str("host", info.host()).Uint16("port", info.port).
		Str("database", info.db).Str("schema", info.schema).Str("sslmode", info.sslmode).
		Int32("max_conns", maxConns).Bool("listen", cfg.Database.Listen).Bool("migrate", cfg.Database.Migrate).
		Msg("database configured")
	if tlsWarningNeeded(info) {
		log.Warn().Str("host", info.host()).Str("sslmode", info.sslmode).
			Msg("postgres connection may be unencrypted: sslmode is disable, allow or prefer and the host is not loopback or a Unix socket; consider sslmode=verify-full")
	}

	if err := retryConnect(ctx, log, connectRetry, rawURL, pool.Ping); err != nil {
		return nil, err
	}

	opts := []postkeep.PostgresOption{
		postkeep.WithPostgresPool(pool),
		postkeep.WithPostgresListen(cfg.Database.Listen),
		postkeep.WithPostgresMigrate(cfg.Database.Migrate),
	}
	if cfg.Database.Schema != "" {
		opts = append(opts, postkeep.WithPostgresSchema(cfg.Database.Schema))
	}

	// Migrations on start (ADR-0008 D6) and the startup version check. With
	// database.migrate=false, postkeepd runs no DDL: the library's exported
	// postgres.CheckSchemaVersion reads the schema version (the same check
	// OpenDB runs with SkipMigrate; PR 95 comment 810 and review 156):
	//   - behind: refuse to start, with the D6 message;
	//   - ahead: continue; NewPostgres logs the one ahead warning through the
	//     library (PR 97 comment 847), so postkeepd does not log it again;
	//   - equal: continue.
	// NewPostgres below then opens with SkipMigrate and repeats that same
	// check on the same pool, so the version is read twice at startup.
	if !cfg.Database.Migrate {
		st, err := postgres.CheckSchemaVersion(ctx, "", postgres.Options{Pool: pool, Schema: cfg.Database.Schema})
		if err != nil {
			if errors.Is(err, postgres.ErrMigrationsPending) {
				return nil, schemaPendingError(st)
			}
			return nil, fmt.Errorf("postkeepd: check postgres schema version: %w", redactError(err, rawURL))
		}
	}

	pg, err := postkeep.NewPostgres(ctx, "", opts...)
	if err != nil {
		if errors.Is(err, postgres.ErrMigrationsPending) {
			// The schema fell behind between the explicit check above
			// and this open. The library error names the versions, so
			// wrap it instead of printing a zero SchemaStatus.
			return nil, schemaPendingRaceError(redactError(err, rawURL))
		}
		return nil, fmt.Errorf("postkeepd: open store: %w", redactError(err, rawURL))
	}
	ok = true
	return &openedStore{
		store: pg,
		ready: pool.Ping,
		close: func() error {
			err := pg.Close()
			pool.Close()
			return err
		},
	}, nil
}

// schemaPendingError is the ADR-0008 D6 startup message for a schema that is
// behind this binary.
func schemaPendingError(st postgres.SchemaStatus) error {
	return fmt.Errorf("postkeepd: database schema is at version %d, this postkeepd needs %d; "+
		`run "postkeepd migrate up" or set database.migrate=true: %w`, st.Current, st.Latest, postgres.ErrMigrationsPending)
}

// schemaPendingRaceError is the D6 startup message for the rare case where
// NewPostgres reports a pending schema after the explicit check passed. The
// wrapped library error carries the current and wanted versions.
func schemaPendingRaceError(err error) error {
	return fmt.Errorf("postkeepd: database schema is behind this postkeepd; "+
		`run "postkeepd migrate up" or set database.migrate=true: %w`, err)
}

// postgresMaxConns applies ADR-0008 D2: database.max_conns, else
// pool_max_conns from the URL, else 4. pgx keeps pool_max_conns in
// RuntimeParams until pgxpool.ParseConfig consumes it, so read it there.
func postgresMaxConns(configured int32, cc *pgx.ConnConfig) (int32, error) {
	if configured < 0 {
		return 0, errors.New("postkeepd: database.max_conns must be >= 0")
	}
	if configured > 0 {
		return configured, nil
	}
	if s, ok := cc.RuntimeParams["pool_max_conns"]; ok {
		n, err := strconv.ParseInt(s, 10, 32)
		if err != nil || n < 1 {
			return 0, errors.New("postkeepd: database.url: pool_max_conns must be a positive integer")
		}
		return int32(n), nil
	}
	return defaultPostgresMaxConns, nil
}

// postgresInfo is the redacted description of a Postgres connection for the
// startup log: driver, host, port, database, schema and sslmode only.
type postgresInfo struct {
	hosts   []string
	port    uint16
	db      string
	schema  string
	sslmode string
	// plainPossible is set when some connection attempt may be unencrypted.
	plainPossible bool
}

func (p postgresInfo) host() string { return strings.Join(p.hosts, ",") }

const defaultSchemaName = "postkeep"

// describePostgres extracts the loggable fields and the TLS situation from a
// parsed pgx config.
func describePostgres(cc *pgx.ConnConfig, rawURL, schema string) postgresInfo {
	info := postgresInfo{db: cc.Database, port: cc.Port, schema: schema}
	if info.schema == "" {
		info.schema = defaultSchemaName
	}
	plain := cc.TLSConfig == nil
	plainFallback := false
	tlsFallback := false
	seen := map[string]bool{}
	addHost := func(h string) {
		if !seen[h] {
			seen[h] = true
			info.hosts = append(info.hosts, h)
		}
	}
	addHost(cc.Host)
	for _, f := range cc.Fallbacks {
		addHost(f.Host)
		if f.TLSConfig == nil {
			plainFallback = true
		} else {
			tlsFallback = true
		}
	}
	switch {
	case !plain && !plainFallback:
		info.sslmode = "require or stricter"
	case !plain && plainFallback:
		info.sslmode = "prefer"
	case plain && tlsFallback:
		info.sslmode = "allow"
	default:
		info.sslmode = "disable"
	}
	if m := explicitSSLMode(rawURL); m != "" {
		info.sslmode = m
	}
	info.plainPossible = plain || plainFallback
	return info
}

// explicitSSLMode returns the sslmode written in the URL query, or PGSSLMODE,
// lower-cased, or "" when neither sets it. It is only used for the log label.
func explicitSSLMode(rawURL string) string {
	if u, err := url.Parse(rawURL); err == nil {
		if m := u.Query().Get("sslmode"); m != "" {
			return strings.ToLower(m)
		}
	}
	return strings.ToLower(os.Getenv("PGSSLMODE"))
}

// tlsWarningNeeded reports whether the startup TLS warning applies: the
// connection may be unencrypted (effective sslmode disable, allow or prefer)
// and at least one host is neither loopback nor a Unix socket (ADR-0008 D2).
func tlsWarningNeeded(info postgresInfo) bool {
	if !info.plainPossible {
		return false
	}
	for _, h := range info.hosts {
		if !isLocalHost(h) {
			return true
		}
	}
	return false
}

// isLocalHost reports whether host is a Unix socket directory (absolute
// path), "localhost", or a loopback IP.
func isLocalHost(host string) bool {
	if strings.HasPrefix(host, "/") || strings.EqualFold(host, "localhost") {
		return true
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsLoopback()
	}
	return false
}
