// Package drivertest is the behavioral conformance suite for store drivers.
//
// Every driver (store/sqlite today, Postgres later) runs the same contract
// from one of its own tests:
//
//	func TestDriverSuite(t *testing.T) {
//		drivertest.Run(t, func(t *testing.T) (store.Store, func()) {
//			s := openFreshStore(t) // empty database, migrations applied
//			return s, func() { s.Close() }
//		})
//	}
//
// The suite talks to the driver only through store.Store. Each leaf subtest
// asks the OpenFunc for a fresh, empty, migrated store, so cases never share
// state and opening an empty database doubles as the "migrations apply from
// scratch" check.
//
// Driver-specific behavior (SQLite pragmas, IncrementalVacuum, claim-race
// stress, body-size caps) stays in the driver's own tests.
package drivertest
