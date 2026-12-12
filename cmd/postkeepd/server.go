package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/internal/redact"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source/webhook"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/ui"
)

// httpSource is the source.Source postkeepd registers with the Client. Its
// Run serves postkeepd's single HTTP server: the webhook Handler is mounted
// on the shared mux with the Client as Ingester (so there is no second
// ingest path), next to /healthz, /readyz, /metrics, the /api routes, and the embedded UI. The
// webhook Source's own listener (Run / Serve) is never used.
type httpSource struct {
	wh      *webhook.Source
	ln      net.Listener
	errc    chan error // receives a non-shutdown Serve error
	tl      timelineLoader
	replay  eventReplayer
	bulk    bulkReplayer
	bulkMax int // bulk replay cap (replay.max_events)
	store   apiStore
	jobs    jobActions
	log     zerolog.Logger
	now     func() time.Time
	extras  apiExtras
	auth    func(http.Handler) http.Handler
	ready   func(context.Context) error
	metrics http.Handler
	redact  *redact.Redactor // nil means the built-in redacted headers only
}

var _ source.Source = (*httpSource)(nil)

func newHTTPSource(wh *webhook.Source, ln net.Listener, tl timelineLoader) *httpSource {
	return &httpSource{wh: wh, ln: ln, errc: make(chan error, 1), tl: tl}
}

func (s *httpSource) Name() string { return s.wh.Name() }

func newHTTPServer(ctx context.Context, h http.Handler) *http.Server {
	srv := webhook.HTTPServer(h)
	// In-flight requests keep their context through shutdown so their
	// commits finish.
	srv.BaseContext = func(net.Listener) context.Context { return context.WithoutCancel(ctx) }
	return srv
}

// withNoSniff is the process-wide wrapper that sets
// X-Content-Type-Options: nosniff on every response, including /api
// JSON, webhook ingest, and Basic-auth 401s that fire before the UI
// handler. It does not add CORS headers.
func withNoSniff(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func (s *httpSource) Run(ctx context.Context, in source.Ingester) error {
	srv := newHTTPServer(ctx, s.handler(in))
	done := make(chan error, 1)
	go func() { done <- srv.Serve(s.ln) }()
	select {
	case err := <-done:
		err = fmt.Errorf("postkeepd: serve: %w", err)
		s.errc <- err
		return err
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	err := srv.Shutdown(sctx)
	if serr := <-done; !errors.Is(serr, http.ErrServerClosed) && err == nil {
		err = serr
	}
	if err != nil {
		return fmt.Errorf("postkeepd: shutdown: %w", err)
	}
	return nil
}

// mux is the shared HTTP surface: webhooks, health, readiness, metrics,
// the timeline and list APIs, and the embedded UI (SPA fallback on unknown
// non-/api paths).
func (s *httpSource) mux(in source.Ingester) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/in/", s.wh.Handler(in))
	mux.HandleFunc("GET /healthz", serveHealthz)
	mux.Handle("GET /readyz", serveReadyz(s.ready))
	if s.metrics != nil {
		mux.Handle("GET /metrics", s.metrics)
	} else {
		mux.HandleFunc("GET /metrics", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		})
	}
	mux.Handle(timelinePattern, withETag(timelineHandler{load: s.tl, log: s.log, redact: s.redact}))
	mux.Handle(replayPattern, replayHandler{replay: s.replay, log: s.log, now: s.now})
	mux.Handle(bulkReplayPattern, bulkReplayHandler{replay: s.bulk, max: s.bulkMax, log: s.log})
	apiHandler{store: s.store, jobs: s.jobs, log: s.log, now: s.now, extras: s.extras}.register(mux)
	uih, err := ui.Handler()
	if err != nil {
		// The UI is go:embed'd at compile time; a failure here is a broken binary.
		panic(err)
	}
	mux.Handle("/", uih)
	return mux
}
