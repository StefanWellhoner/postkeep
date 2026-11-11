package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source/webhook"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/ui"
)

// httpSource is the source.Source postkeepd registers with the Client. Its
// Run serves postkeepd's single HTTP server: the webhook Handler is mounted
// on the shared mux with the Client as Ingester (so there is no second
// ingest path), next to /healthz, the /api routes, and the embedded UI. The
// webhook Source's own listener (Run / Serve) is never used.
type httpSource struct {
	wh     *webhook.Source
	ln     net.Listener
	errc   chan error // receives a non-shutdown Serve error
	tl     timelineLoader
	store  apiStore
	log    zerolog.Logger
	now    func() time.Time
	extras apiExtras
	auth   func(http.Handler) http.Handler
}

var _ source.Source = (*httpSource)(nil)

func newHTTPSource(wh *webhook.Source, ln net.Listener, tl timelineLoader) *httpSource {
	return &httpSource{wh: wh, ln: ln, errc: make(chan error, 1), tl: tl}
}

func (s *httpSource) Name() string { return s.wh.Name() }

func newHTTPServer(h http.Handler, ctx context.Context) *http.Server {
	srv := webhook.HTTPServer(h)
	// In-flight requests keep their context through shutdown so their
	// commits finish.
	srv.BaseContext = func(net.Listener) context.Context { return context.WithoutCancel(ctx) }
	return srv
}

func (s *httpSource) Run(ctx context.Context, in source.Ingester) error {
	srv := newHTTPServer(s.handler(in), ctx)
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

// mux is the shared HTTP surface: webhooks, health, the timeline and
// list APIs, and the embedded UI (SPA fallback on unknown non-/api paths).
func (s *httpSource) mux(in source.Ingester) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/in/", s.wh.Handler(in))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.Handle(timelinePattern, timelineHandler{load: s.tl, log: s.log})
	apiHandler{store: s.store, log: s.log, now: s.now, extras: s.extras}.register(mux)
	uih, err := ui.Handler()
	if err != nil {
		// The UI is go:embed'd at compile time; a failure here is a broken binary.
		panic(err)
	}
	mux.Handle("/", uih)
	return mux
}
