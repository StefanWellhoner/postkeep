//go:build !postgres

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const wantD3 = `postkeepd: database.url uses Postgres, but this build of postkeepd does not include Postgres support.
Use the official Docker image (gitea.wellhoner.com/stefan.wellhoner/postkeep) or a release binary
(https://gitea.wellhoner.com/stefan.wellhoner/postkeep/releases), or build with:
  go install -tags postgres gitea.wellhoner.com/stefan.wellhoner/postkeep/cmd/postkeepd@latest`

func TestD3ErrorWithoutPostgresTag(t *testing.T) {
	if errNoPostgresSupport.Error() != wantD3 {
		t.Fatalf("D3 text differs:\n%s", errNoPostgresSupport)
	}
	for _, scheme := range []string{"postgres", "postgresql"} {
		t.Run(scheme, func(t *testing.T) {
			dir := t.TempDir()
			dbPath := filepath.Join(dir, "fallback.db")
			rawURL := fmt.Sprintf("%s://u:%s@127.0.0.1:1/db?sslmode=disable", scheme, dbSecret)
			cfg := writeConfig(t, "c.yaml", fmt.Sprintf(dbTestHead+"db: %q\ndatabase:\n  url: %q\n", dbPath, rawURL))
			var buf bytes.Buffer
			err := run(context.Background(), []string{"-config", cfg}, &buf, func(string) { t.Error("started listening") })
			if err == nil || err.Error() != wantD3 {
				t.Fatalf("err = %v, want the D3 message", err)
			}
			out := buf.String()
			if strings.Contains(out, dbSecret) || strings.Contains(out, scheme+"://") {
				t.Fatalf("logs contain the URL or password:\n%s", out)
			}
			if _, serr := os.Stat(dbPath); serr == nil {
				t.Fatal("fell back to SQLite")
			}
		})
	}
}

// TestMigrateD3ErrorWithoutPostgresTag runs the real subcommand path: "postkeepd
// migrate" against a Postgres URL stops with the D3 message before opening
// anything, whichever setting carries the URL.
func TestMigrateD3ErrorWithoutPostgresTag(t *testing.T) {
	for _, action := range []string{"up", "status"} {
		for _, key := range []string{"POSTKEEP_DATABASE_URL", "POSTKEEP_DATABASE_MIGRATE_URL"} {
			t.Run(action+"/"+key, func(t *testing.T) {
				clearMigrateEnv(t)
				t.Setenv(key, "postgresql://u:"+dbSecret+"@127.0.0.1:1/db?sslmode=disable")
				var stdout, stderr bytes.Buffer
				err := execute(context.Background(), []string{"migrate", action}, &stdout, &stderr)
				if err == nil || err.Error() != wantD3 {
					t.Fatalf("err = %v, want the D3 message", err)
				}
				var fin bytes.Buffer
				if code := finish(err, &fin); code != 1 {
					t.Errorf("exit code = %d, want 1", code)
				}
				if all := stdout.String() + stderr.String() + fin.String(); strings.Contains(all, dbSecret) || strings.Contains(all, "postgresql://") {
					t.Fatalf("output leaks the URL or password:\n%s", all)
				}
			})
		}
	}
}
