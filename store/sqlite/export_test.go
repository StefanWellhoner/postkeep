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

// EncodeHeadersForTest returns the stored JSON form of headers.
func EncodeHeadersForTest(h map[string]string) (string, error) { return encodeHeaders(h) }

// OptionsForTest returns the options applied by OpenDB (after defaults).
func (db *DB) OptionsForTest() Options { return db.c.opts }
