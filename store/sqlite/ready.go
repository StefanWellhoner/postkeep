package sqlite

import (
	"context"
	"fmt"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/internal/migrate"
)

// Ready reports whether the database is open, every embedded migration has
// been applied, and the writer connection is reachable. postkeepd uses this
// for GET /readyz.
func (db *DB) Ready(ctx context.Context) error {
	if db == nil || db.c == nil || db.c.writer == nil {
		return fmt.Errorf("sqlite: store not open")
	}
	if err := db.c.writer.PingContext(ctx); err != nil {
		return fmt.Errorf("sqlite: writer: %w", err)
	}
	if db.c.reader != nil {
		if err := db.c.reader.PingContext(ctx); err != nil {
			return fmt.Errorf("sqlite: reader: %w", err)
		}
	}
	migs, err := migrate.FromFS(migrationsFS, "migrations")
	if err != nil {
		return fmt.Errorf("sqlite: load migrations: %w", err)
	}
	if err := migrate.EnsureApplied(ctx, db.c.writer, migs); err != nil {
		return fmt.Errorf("sqlite: %w", err)
	}
	return nil
}
