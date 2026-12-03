package postgres_test

import (
	"testing"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/drivertest"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/postgres"
)

// TestDriverSuite runs the shared store conformance suite, unchanged,
// against Postgres. Every case gets its own database cloned from the
// migrated template. Postgres-only behaviour (concurrent claimers, LISTEN
// across handles, purge against manual retry) is covered in jobs_test.go.
func TestDriverSuite(t *testing.T) {
	drivertest.Run(t, func(t *testing.T) (store.Store, func()) {
		// openFresh closes the store and drops its database on cleanup.
		return openFresh(t, postgres.Options{}), nil
	})
}
