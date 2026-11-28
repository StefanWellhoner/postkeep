// Command postkeepd is the standalone Postkeep server.
//
// It is built only on the public postkeep.Client API, the same surface
// embedders use: it opens a SQLite store, builds a Client, registers the
// webhook Source and serves it on one HTTP listener until SIGINT/SIGTERM,
// then stops gracefully. Routing rules from the config (routing.rules) are
// added with AddRule before Start, and every configured HTTP target (targets)
// gets a built-in forwarding worker under kind "forward.<name>" (PK-34).
// The same listener also serves GET /api/events/{id}/timeline (PK-39),
// POST /api/events/{id}/replay (PK-38),
// the list, counts and queue pause/resume APIs (PK-73), and the embedded
// web UI (PK-43). Configuration comes from a file
// read with Viper (see postkeepd.example.yaml).
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"os/signal"
	"syscall"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/forward"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source/webhook"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store/sqlite"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stderr, nil); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run starts postkeepd and blocks until ctx is done or the server fails.
// ready, if non-nil, is called with the bound listen address once serving.
func run(ctx context.Context, args []string, stderr io.Writer, ready func(addr string)) error {
	fs := flag.NewFlagSet("postkeepd", flag.ContinueOnError)
	fs.SetOutput(stderr)
	cfgPath := fs.String("config", os.Getenv(envPrefix+"_CONFIG"), "path to config file (env POSTKEEP_CONFIG)")
	showVersion := fs.Bool("version", false, "print version and exit")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *showVersion {
		fmt.Fprintf(stderr, "postkeepd %s (commit %s, built %s)\n", version, commit, date)
		return nil
	}
	cfg, err := loadConfig(*cfgPath)
	if err != nil {
		return err
	}
	level, err := zerolog.ParseLevel(cfg.LogLevel)
	if err != nil {
		return fmt.Errorf("postkeepd: log_level: %w", err)
	}
	log := zerolog.New(stderr).Level(level).With().Timestamp().Str("service", "postkeepd").Logger()

	db, err := sqlite.OpenDB(ctx, cfg.DB, storeOptions(cfg))
	if err != nil {
		return fmt.Errorf("postkeepd: open store: %w", err)
	}
	defer func() { _ = db.Close() }()

	metrics, err := newMetricsExporter()
	if err != nil {
		return err
	}
	defer func() { _ = metrics.provider.Shutdown(context.Background()) }()

	client, err := postkeep.New(db, postkeep.Options{Logger: log, MeterProvider: metrics.provider})
	if err != nil {
		return err
	}
	for _, tc := range cfg.Targets {
		f, err := forward.New(tc.Target(), log)
		if err != nil {
			return fmt.Errorf("postkeepd: %w", err)
		}
		if err := forward.Register(client, f, nil); err != nil {
			return fmt.Errorf("postkeepd: target %q: %w", tc.Name, err)
		}
		t := f.Target()
		host := ""
		if u, err := url.Parse(t.URL); err == nil {
			host = u.Host // never log the full URL: its query may hold a secret
		}
		log.Info().Str("target", t.Name).Str("kind", f.Kind()).Str("method", t.Method).Str("host", host).
			Dur("timeout", t.Timeout).Bool("allow_private_networks", t.AllowPrivateNetworks).Msg("http target registered")
		if t.AllowPrivateNetworks {
			log.Warn().Str("target", t.Name).Msg("http target may reach private networks (allow_private_networks)")
		}
	}
	for _, r := range cfg.Routing.Rules {
		if err := client.AddRule(r.Rule()); err != nil {
			return fmt.Errorf("postkeepd: routing rule %q: %w", r.Name, err)
		}
		log.Info().Str("rule", r.Name).Str("source", r.Source).Str("endpoint", r.Endpoint).
			Str("kind", r.Kind).Str("queue", r.Queue).Msg("routing rule added")
	}
	if len(cfg.Routing.Rules) == 0 {
		log.Info().Msg("no routing rules configured; events are stored, no jobs enqueued")
	}
	wcfg := cfg.webhookConfig()
	wcfg.Logger = log
	wh, err := webhook.New(wcfg)
	if err != nil {
		return err
	}
	auth, err := cfg.Auth.middleware(log)
	if err != nil {
		return err
	}
	// Listen before Start so a bad address fails startup, not a goroutine.
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("postkeepd: listen: %w", err)
	}
	srv := newHTTPSource(wh, ln, client)
	srv.auth = auth
	srv.store = client.Store()
	srv.jobs = client
	srv.replay = client
	srv.log = log
	srv.ready = db.Ready
	srv.metrics = metrics.handler
	srv.redact = cfg.redactor()
	if len(cfg.RedactHeaders) > 0 {
		// Header names only, never values.
		log.Info().Strs("headers", cfg.RedactHeaders).Msg("extra redacted headers configured (defaults always apply)")
	}
	srv.extras = apiExtras{
		WebhookEndpoints: len(cfg.Webhook.Endpoints),
		RoutingRules:     len(cfg.Routing.Rules),
		HTTPTargets:      len(cfg.Targets),
	}
	if err := client.RegisterSource(srv); err != nil {
		_ = ln.Close()
		return err
	}
	// Start with a context that outlives ctx: cancelling Start's context is
	// a hard stop, and we want Stop to drain gracefully.
	if err := client.Start(context.WithoutCancel(ctx)); err != nil {
		_ = ln.Close()
		return err
	}
	for _, e := range cfg.Webhook.Endpoints {
		ev := log.Info().Str("endpoint", e.Name).Str("path", "/in/"+e.Name)
		if e.Secret == "" {
			// Open endpoint: anyone who can reach it can store events.
			log.Warn().Str("endpoint", e.Name).Msg("webhook endpoint has no secret; it is open")
		}
		ev.Msg("webhook endpoint ready")
	}
	log.Info().Str("addr", ln.Addr().String()).Str("db", cfg.DB).Msg("postkeepd listening")
	if ready != nil {
		ready(ln.Addr().String())
	}

	var serveErr error
	select {
	case <-ctx.Done():
		log.Info().Msg("postkeepd shutting down")
	case serveErr = <-srv.errc:
		log.Error().Err(serveErr).Msg("postkeepd http server failed")
	}
	sctx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	stopErr := client.Stop(sctx)
	return errors.Join(serveErr, stopErr)
}

// storeOptions maps process config onto sqlite.Options. MaxHeaderBytes is
// left at zero so OpenDB applies the 64 KiB default; there is no postkeepd
// config key for it (PK-79).
func storeOptions(cfg Config) sqlite.Options {
	return sqlite.Options{MaxBodyBytes: cfg.Webhook.MaxBodyBytes}
}
