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
)

// httpSource is the source.Source postkeepd registers with the Client. Its
// Run serves postkeepd's single HTTP server: the webhook Handler is mounted
// on the shared mux with the Client as Ingester (so there is no second
// ingest path), next to /healthz and GET /api/events/{id}/timeline. The
// webhook Source's own listener (Run / Serve) is never used.
type httpSource struct {
	wh   *webhook.Source
	ln   net.Listener
	errc chan error // receives a non-shutdown Serve error
	tl   timelineLoader
	auth func(http.Handler) http.Handler
	log  zerolog.Logger
}

var _ source.Source = (*httpSource)(nil)

func newHTTPSource(wh *webhook.Source, ln net.Listener, tl timelineLoader) *httpSource {
	return &httpSource{wh: wh, ln: ln, errc: make(chan error, 1), tl: tl}
}

func (s *httpSource) Name() string { return s.wh.Name() }

func (s *httpSource) Run(ctx context.Context, in source.Ingester) error {
	srv := &http.Server{
		Handler:           s.handler(in),
		ReadHeaderTimeout: 10 * time.Second,
		// In-flight requests keep their context through shutdown so their
		// commits finish.
		BaseContext: func(net.Listener) context.Context { return context.WithoutCancel(ctx) },
	}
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

// mux is the shared HTTP surface: webhooks, health, and the timeline API.
func (s *httpSource) mux(in source.Ingester) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("/in/", s.wh.Handler(in))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = w.Write([]byte("ok\n"))
	})
	mux.Handle(timelinePattern, timelineHandler{load: s.tl, log: s.log})
	return mux
}
