package main

import (
	"context"
	"fmt"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

// openedStore is a store opened from the configured database, with the
// readiness check for GET /readyz and a close func.
type openedStore struct {
	store store.Store
	ready func(context.Context) error
	close func() error
	// sqlitePath is the SQLite file for the listening log; empty for
	// Postgres, whose URL is never logged.
	sqlitePath string
}

// openStore resolves database.url / db and opens the selected driver. The
// Postgres side lives in store_postgres.go (built with -tags postgres) or
// store_nopostgres.go (the D3 error); nothing else in postkeepd knows about
// the build tag (ADR-0008 D1).
func openStore(ctx context.Context, log zerolog.Logger, cfg Config) (*openedStore, error) {
	target, err := resolveDatabase(cfg)
	if err != nil {
		return nil, err
	}
	if target.kind == driverPostgres && !postgresSupport {
		// D3: before opening anything or logging the URL.
		return nil, errNoPostgresSupport
	}
	logDatabaseSelection(log, target)
	if target.kind == driverPostgres {
		return openPostgresStore(ctx, log, cfg, target)
	}
	return openSQLiteStore(ctx, log, cfg, target)
}

// openSQLiteStore opens SQLite exactly as postkeepd always has.
func openSQLiteStore(ctx context.Context, log zerolog.Logger, cfg Config, target databaseTarget) (*openedStore, error) {
	if !cfg.Database.Migrate {
		log.Warn().Msg("database.migrate=false has no effect with SQLite, which migrates on start")
	}
	db, err := sqlite.OpenDB(ctx, target.sqlitePath, storeOptions(cfg))
	if err != nil {
		return nil, fmt.Errorf("postkeepd: open store: %w", err)
	}
	return &openedStore{
		store:      db,
		ready:      db.Ready,
		close:      db.Close,
		sqlitePath: target.sqlitePath,
	}, nil
}

// retryPolicy makes the connect retry testable without waiting 60 seconds.
type retryPolicy struct {
	window  time.Duration
	initial time.Duration
	max     time.Duration
	now     func() time.Time
	sleep   func(ctx context.Context, d time.Duration) error
}

// retryConnect calls ping until it succeeds, ctx is done, or the window has
// passed since the first attempt. Each attempt gets a deadline at the end of
// the window. Each failed attempt is logged as a
// warning, with secrets removed from the error. The returned error is the
// last ping error, redacted.
func retryConnect(ctx context.Context, log zerolog.Logger, p retryPolicy, rawURL string, ping func(context.Context) error) error {
	start := p.now()
	backoff := p.initial
	for attempt := 1; ; attempt++ {
		// Cap each attempt to the time left in the window, so one hung
		// connect (pgx sets no connect timeout by default) cannot push
		// startup past the window.
		attemptCtx, cancel := context.WithTimeout(ctx, max(p.window-p.now().Sub(start), 0))
		err := ping(attemptCtx)
		cancel()
		if err == nil {
			if attempt > 1 {
				log.Info().Int("attempt", attempt).Msg("connected to postgres")
			}
			return nil
		}
		if ctx.Err() != nil {
			return redactError(err, rawURL)
		}
		elapsed := p.now().Sub(start)
		remaining := p.window - elapsed
		if remaining <= 0 {
			log.Warn().Err(redactError(err, rawURL)).Int("attempt", attempt).
				Msg("postgres is not reachable; giving up after the startup retry window")
			return fmt.Errorf("postkeepd: postgres is not reachable after %s: %w", p.window, redactError(err, rawURL))
		}
		wait := min(backoff, remaining)
		log.Warn().Err(redactError(err, rawURL)).Int("attempt", attempt).Dur("retry_in", wait).
			Msg("postgres is not reachable yet; retrying")
		if serr := p.sleep(ctx, wait); serr != nil {
			return redactError(err, rawURL)
		}
		backoff = min(backoff*2, p.max)
	}
}

// storeOptions maps process config onto sqlite.Options. MaxHeaderBytes is
// left at zero so OpenDB applies the 64 KiB default; there is no postkeepd
// config key for it (PK-79).
func storeOptions(cfg Config) sqlite.Options {
	return sqlite.Options{MaxBodyBytes: cfg.Webhook.MaxBodyBytes}
}
