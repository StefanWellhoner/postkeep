// Package sqlite is the SQLite driver for store. It owns schema migrations and
// sqlc-generated queries under this directory and must not be imported by the
// library core—only by cmd/postkeepd or other wiring.
package sqlite

import (
	_ "modernc.org/sqlite" // pure-Go SQLite driver; CGO_ENABLED=0
)
