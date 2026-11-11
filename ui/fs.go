package ui

import (
	"embed"
	"fmt"
	"io/fs"
)

// distFS is the committed Vite build output. go:embed cannot walk
// outside this directory, so the built files live under web/dist.
//
//go:embed web/dist
var distFS embed.FS

// FS returns the embedded UI build rooted at the dist directory.
func FS() (fs.FS, error) {
	sub, err := fs.Sub(distFS, "web/dist")
	if err != nil {
		return nil, fmt.Errorf("ui: embed dist: %w", err)
	}
	return sub, nil
}
