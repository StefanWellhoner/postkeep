package sqlite_test

import (
	"path/filepath"
	"testing"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/drivertest"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

// TestDriverSuite runs the shared store conformance suite against SQLite.
// Every case gets a new database file, so Open migrates from empty each time.
// SQLite-only behavior (pragmas, vacuum, claim races, body cap) is covered in
// sqlite_test.go.
func TestDriverSuite(t *testing.T) {
	drivertest.Run(t, func(t *testing.T) (store.Store, func()) {
		path := filepath.Join(t.TempDir(), "conformance.db")
		db, err := sqlite.OpenDB(t.Context(), path, sqlite.Options{})
		if err != nil {
			t.Fatalf("OpenDB: %v", err)
		}
		return db, func() {
			if err := db.Close(); err != nil {
				t.Errorf("Close: %v", err)
			}
		}
	})
}
