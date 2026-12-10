package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
)

// dbSecret is a distinctive password used to spot leaks into errors or logs.
const dbSecret = "pk101-db-pw-7c2e9a"

const dbTestHead = "listen: 127.0.0.1:0\nauth:\n  disabled: true\nwebhook:\n  endpoints:\n    - name: a\n"

func TestResolveDatabaseURLSelection(t *testing.T) {
	tests := []struct {
		name       string
		db         string
		url        string
		wantKind   driverKind
		wantPath   string
		wantPG     string
		wantURLWin bool
		wantErr    error
	}{
		{name: "db only", db: "postkeep.db", wantKind: driverSQLite, wantPath: "postkeep.db"},
		{name: "postgres scheme", db: "x.db", url: "postgres://u:" + dbSecret + "@h/db", wantKind: driverPostgres, wantPG: "postgres://u:" + dbSecret + "@h/db", wantURLWin: true},
		{name: "postgresql scheme", url: "postgresql://h/db", wantKind: driverPostgres, wantPG: "postgresql://h/db", wantURLWin: true},
		{name: "upper-case scheme", url: "POSTGRES://h/db", wantKind: driverPostgres, wantPG: "POSTGRES://h/db", wantURLWin: true},
		{name: "sqlite relative", db: "x.db", url: "sqlite:data/p.db", wantKind: driverSQLite, wantPath: "data/p.db", wantURLWin: true},
		{name: "sqlite dot relative", url: "sqlite:./p.db", wantKind: driverSQLite, wantPath: "./p.db", wantURLWin: true},
		{name: "sqlite absolute", url: "sqlite:///var/lib/p.db", wantKind: driverSQLite, wantPath: "/var/lib/p.db", wantURLWin: true},
		{name: "sqlite percent-encoded", url: "sqlite:my%20db.sqlite", wantKind: driverSQLite, wantPath: "my db.sqlite", wantURLWin: true},
		{name: "sqlite with host", url: "sqlite://host/p.db", wantErr: errUnsupportedDatabaseURL},
		{name: "sqlite without path", url: "sqlite:", wantErr: errEmptySQLiteURL},
		{name: "other scheme", url: "mysql://u:" + dbSecret + "@h/db", wantErr: errUnsupportedDatabaseURL},
		{name: "key/value DSN", url: "host=h user=u password=" + dbSecret, wantErr: errUnsupportedDatabaseURL},
		{name: "bare path", url: "postkeep.db", wantErr: errUnsupportedDatabaseURL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := Config{DB: tt.db, Database: DatabaseConfig{URL: tt.url}}
			got, err := resolveDatabase(cfg)
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				if strings.Contains(err.Error(), dbSecret) || (len(tt.url) > len("sqlite:") && strings.Contains(err.Error(), tt.url)) {
					t.Fatalf("error echoes the URL or password: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.kind != tt.wantKind || got.sqlitePath != tt.wantPath || got.postgresURL != tt.wantPG || got.urlWins != tt.wantURLWin {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestDatabaseURLFileRules(t *testing.T) {
	pgURL := "postgres://u:" + dbSecret + "@h/db"
	tests := []struct {
		name    string
		url     string
		file    *string
		missing bool
		wantURL string
		wantErr error
	}{
		{name: "file only", file: ptr(pgURL), wantURL: pgURL},
		{name: "trailing newline stripped", file: ptr(pgURL + "\n"), wantURL: pgURL},
		{name: "trailing CRLF stripped", file: ptr(pgURL + "\r\n"), wantURL: pgURL},
		{name: "only one trailing newline stripped", file: ptr(pgURL + "\n\n"), wantURL: pgURL + "\n"},
		{name: "both", url: pgURL, file: ptr(pgURL), wantErr: errURLAndURLFile},
		{name: "empty file", file: ptr(""), wantErr: errEmptyURLFile},
		{name: "newline only", file: ptr("\n"), wantErr: errEmptyURLFile},
		{name: "whitespace only", file: ptr("  \n"), wantErr: errEmptyURLFile},
		{name: "missing file", missing: true, wantErr: os.ErrNotExist},
		{name: "url only", url: pgURL, wantURL: pgURL},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := dbTestHead + "db: x.db\n"
			if tt.url != "" || tt.file != nil || tt.missing {
				body += "database:\n"
			}
			if tt.url != "" {
				body += fmt.Sprintf("  url: %q\n", tt.url)
			}
			switch {
			case tt.missing:
				body += fmt.Sprintf("  url_file: %q\n", filepath.Join(t.TempDir(), "nope"))
			case tt.file != nil:
				p := filepath.Join(t.TempDir(), "url")
				if err := os.WriteFile(p, []byte(*tt.file), 0o600); err != nil {
					t.Fatal(err)
				}
				body += fmt.Sprintf("  url_file: %q\n", p)
			}
			cfg, err := loadConfig(writeConfig(t, "c.yaml", body))
			if tt.wantErr != nil {
				if !errors.Is(err, tt.wantErr) {
					t.Fatalf("err = %v, want %v", err, tt.wantErr)
				}
				if !strings.Contains(err.Error(), "database.url_file") {
					t.Fatalf("error does not name database.url_file: %v", err)
				}
				if strings.Contains(err.Error(), dbSecret) {
					t.Fatalf("error leaks password: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Database.URL != tt.wantURL {
				t.Fatalf("url = %q, want %q", cfg.Database.URL, tt.wantURL)
			}
		})
	}
}

func TestDatabaseConfigDefaultsAndEnv(t *testing.T) {
	cfg, err := loadConfig(writeConfig(t, "c.yaml", dbTestHead))
	if err != nil {
		t.Fatal(err)
	}
	d := cfg.Database
	if d.URL != "" || d.URLFile != "" || d.Schema != "" || d.MaxConns != 0 || !d.Listen || !d.Migrate {
		t.Fatalf("defaults = %+v", d)
	}
	t.Setenv("POSTKEEP_DATABASE_URL", "postgres://h/db")
	t.Setenv("POSTKEEP_DATABASE_SCHEMA", "app_pk")
	t.Setenv("POSTKEEP_DATABASE_MAX_CONNS", "7")
	t.Setenv("POSTKEEP_DATABASE_LISTEN", "false")
	t.Setenv("POSTKEEP_DATABASE_MIGRATE", "false")
	cfg, err = loadConfig(writeConfig(t, "c.yaml", dbTestHead))
	if err != nil {
		t.Fatal(err)
	}
	d = cfg.Database
	if d.URL != "postgres://h/db" || d.Schema != "app_pk" || d.MaxConns != 7 || d.Listen || d.Migrate {
		t.Fatalf("env overrides = %+v", d)
	}
}

func TestVersionListsCompiledDrivers(t *testing.T) {
	var buf bytes.Buffer
	if err := run(context.Background(), []string{"-version"}, &buf, func(string) { t.Error("started") }); err != nil {
		t.Fatal(err)
	}
	want := "drivers: " + compiledDrivers + "\n"
	if !strings.HasSuffix(buf.String(), want) {
		t.Fatalf("version output %q does not end with %q", buf.String(), want)
	}
	if postgresSupport && compiledDrivers != "sqlite, postgres" {
		t.Fatalf("tagged build lists %q", compiledDrivers)
	}
	if !postgresSupport && compiledDrivers != "sqlite" {
		t.Fatalf("default build lists %q", compiledDrivers)
	}
}

func TestSQLiteMigrateFalseWarnsAndURLWinsOverDB(t *testing.T) {
	dir := t.TempDir()
	urlPath := filepath.Join(dir, "from-url.db")
	dbPath := filepath.Join(dir, "from-db.db")
	cfg := writeConfig(t, "c.yaml", fmt.Sprintf(dbTestHead+"db: %q\ndatabase:\n  url: %q\n  migrate: false\n", dbPath, "sqlite:"+urlPath))
	ctx, cancel := context.WithCancel(context.Background())
	logs := &syncBuf{}
	errc := make(chan error, 1)
	go func() {
		errc <- run(ctx, []string{"-config", cfg}, logs, func(string) { cancel() })
	}()
	select {
	case <-ctx.Done():
	case err := <-errc:
		t.Fatalf("run: %v\n%s", err, logs)
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("did not start")
	}
	if err := <-errc; err != nil {
		t.Fatalf("run: %v\n%s", err, logs)
	}
	out := logs.String()
	if !strings.Contains(out, "database.url is set; ignoring db") {
		t.Errorf("missing url-wins log:\n%s", out)
	}
	if !strings.Contains(out, "database.migrate=false has no effect with SQLite") {
		t.Errorf("missing sqlite migrate warning:\n%s", out)
	}
	if _, err := os.Stat(urlPath); err != nil {
		t.Errorf("sqlite URL path not opened: %v", err)
	}
	if _, err := os.Stat(dbPath); err == nil {
		t.Errorf("db path was opened although database.url is set")
	}
	if !strings.Contains(out, `"db":"`+urlPath+`"`) {
		t.Errorf("listening log does not show the sqlite URL path:\n%s", out)
	}
}

func TestRetryConnect(t *testing.T) {
	type fakeClock struct{ t time.Time }
	newPolicy := func(window time.Duration) (retryPolicy, *int) {
		clk := &fakeClock{t: time.Unix(0, 0)}
		sleeps := new(int)
		return retryPolicy{
			window:  window,
			initial: time.Second,
			max:     4 * time.Second,
			now:     func() time.Time { return clk.t },
			sleep: func(ctx context.Context, d time.Duration) error {
				*sleeps++
				clk.t = clk.t.Add(d)
				return nil
			},
		}, sleeps
	}
	rawURL := "postgres://u:" + dbSecret + "@h/db"

	t.Run("succeeds after failures", func(t *testing.T) {
		p, sleeps := newPolicy(60 * time.Second)
		calls := 0
		var buf bytes.Buffer
		log := zerolog.New(&buf)
		err := retryConnect(context.Background(), log, p, rawURL, func(context.Context) error {
			calls++
			if calls < 3 {
				return fmt.Errorf("dial error for %s", rawURL)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if calls != 3 || *sleeps != 2 {
			t.Fatalf("calls=%d sleeps=%d", calls, *sleeps)
		}
		if strings.Count(buf.String(), "retrying") != 2 {
			t.Fatalf("want a warning per failed attempt:\n%s", buf.String())
		}
		if strings.Contains(buf.String(), dbSecret) {
			t.Fatalf("log leaks password:\n%s", buf.String())
		}
	})

	t.Run("gives up after window", func(t *testing.T) {
		p, _ := newPolicy(10 * time.Second)
		var buf bytes.Buffer
		err := retryConnect(context.Background(), zerolog.New(&buf), p, rawURL, func(context.Context) error {
			return errors.New("connection refused: password " + dbSecret)
		})
		if err == nil {
			t.Fatal("want error")
		}
		if strings.Contains(err.Error(), dbSecret) || strings.Contains(buf.String(), dbSecret) {
			t.Fatalf("leaks password: %v\n%s", err, buf.String())
		}
		if !strings.Contains(err.Error(), "not reachable after 10s") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("stops when ctx is cancelled", func(t *testing.T) {
		p, _ := newPolicy(time.Minute)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		calls := 0
		err := retryConnect(ctx, zerolog.Nop(), p, rawURL, func(context.Context) error {
			calls++
			return errors.New("refused")
		})
		if err == nil || calls != 1 {
			t.Fatalf("err=%v calls=%d", err, calls)
		}
	})
}

func TestRetryConnectCapsHungPing(t *testing.T) {
	p := retryPolicy{
		window:  300 * time.Millisecond,
		initial: 50 * time.Millisecond,
		max:     100 * time.Millisecond,
		now:     time.Now,
		sleep:   func(context.Context, time.Duration) error { return nil },
	}
	rawURL := "postgres://u:" + dbSecret + "@h/db"
	calls := 0
	start := time.Now()
	err := retryConnect(context.Background(), zerolog.Nop(), p, rawURL, func(ctx context.Context) error {
		calls++
		// A ping that hangs until its context ends, like a TCP connect to a
		// host that drops packets.
		<-ctx.Done()
		return fmt.Errorf("dial tcp: %w", ctx.Err())
	})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatal("want error")
	}
	if calls != 1 {
		t.Fatalf("calls = %d, want 1 (the first attempt uses up the window)", calls)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("hung ping took %s, want it capped to the %s window", elapsed, p.window)
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v, want wrapped context.DeadlineExceeded", err)
	}
	if !strings.Contains(err.Error(), "not reachable after 300ms") {
		t.Fatalf("err = %v, want the retry-window message", err)
	}
}

func TestRedactSecrets(t *testing.T) {
	raw := "postgres://u:" + dbSecret + "@h/db?sslpassword=ssl" + dbSecret
	msg := "failed to connect to `user=u password=" + dbSecret + "`: " + raw
	got := redactSecrets(msg, raw)
	if strings.Contains(got, dbSecret) || strings.Contains(got, raw) {
		t.Fatalf("not redacted: %s", got)
	}
}
