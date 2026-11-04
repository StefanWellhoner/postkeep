package sqlite

import "database/sql"

// RawForTest exposes the writer connection to tests (pragma and schema checks).
func (db *DB) RawForTest() *sql.DB { return db.c.writer }
