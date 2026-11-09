package sqlite

import (
	"database/sql"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/internal/migrate"
)

// RawForTest exposes the writer connection to tests (pragma and schema checks).
func (db *DB) RawForTest() *sql.DB { return db.c.writer }

// LoadMigrationsForTest returns the embedded schema migrations.
func LoadMigrationsForTest() ([]migrate.Migration, error) {
	return migrate.FromFS(migrationsFS, "migrations")
}
