//go:build !postgres

package main

import (
	"context"

	"github.com/rs/zerolog"
)

// postgresSupport reports whether this build of postkeepd links the Postgres
// driver (ADR-0008 D1).
const postgresSupport = false

// compiledDrivers lists the drivers in postkeepd -version.
const compiledDrivers = "sqlite"

// openPostgresStore is never reached without Postgres support: openStore
// returns the D3 error first. It exists so both builds define the same
// function, and it deliberately references no Postgres opener so the linker
// keeps pgx out of the default binary.
func openPostgresStore(_ context.Context, _ zerolog.Logger, _ Config, _ databaseTarget) (*openedStore, error) {
	return nil, errNoPostgresSupport
}

// openPostgresMigrator is never reached without Postgres support:
// "postkeepd migrate" returns the D3 error first. Like openPostgresStore it
// references nothing from the Postgres driver.
func openPostgresMigrator(_ context.Context, _ zerolog.Logger, _ Config, _ databaseTarget) (migrator, error) {
	return nil, errNoPostgresSupport
}
