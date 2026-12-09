//go:build postgres

package main

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

func TestPostgresReadyzAndApplicationName(t *testing.T) {
	dsn := freshPGDatabase(t)
	cfg := writeConfig(t, "c.yaml", dbTestHead+"database:\n  url: \""+dsn+"\"\n")
	ctx, cancel := context.WithCancel(context.Background())
	addrc := make(chan string, 1)
	errc := make(chan error, 1)
	logs := &syncBuf{}
	go func() { errc <- run(ctx, []string{"-config", cfg}, logs, func(a string) { addrc <- a }) }()
	var base string
	select {
	case a := <-addrc:
		base = "http://" + a
	case err := <-errc:
		cancel()
		t.Fatalf("run: %v\n%s", err, logs)
	case <-time.After(30 * time.Second):
		cancel()
		t.Fatal("did not start")
	}
	defer func() {
		cancel()
		if err := <-errc; err != nil {
			t.Errorf("run: %v", err)
		}

	}()
	resp, err := http.Get(base + "/readyz")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("readyz = %d", resp.StatusCode)
	}

	c, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(t.Context())
	var n int
	if err := c.QueryRow(t.Context(),
		"SELECT count(*) FROM pg_stat_activity WHERE application_name = 'postkeepd' AND datname = current_database()",
	).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("no connection with application_name=postkeepd")
	}
}

func TestPostgresInvalidURLDoesNotLeak(t *testing.T) {
	raw := "postgres://u:" + dbSecret + "@h:notaport/db"
	logs, errc, cancel := startPGDaemon(t, raw, "")
	err := stopDaemon(t, errc, cancel)
	if err == nil {
		t.Fatal("want error")
	}
	if strings.Contains(err.Error(), dbSecret) || strings.Contains(err.Error(), "postgres://") {
		t.Fatalf("error leaks URL or password: %v", err)
	}
	if strings.Contains(logs.String(), dbSecret) {
		t.Fatalf("logs leak password:\n%s", logs)
	}
}
