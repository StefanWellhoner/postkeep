package main

import (
	"context"
	"net/http"
	"testing"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source/webhook"
)

func TestHTTPServerTimeouts(t *testing.T) {
	ctx := context.Background()
	srv := newHTTPServer(ctx, http.NotFoundHandler())
	if srv.ReadHeaderTimeout != webhook.DefaultReadHeaderTimeout ||
		srv.ReadTimeout != webhook.DefaultReadTimeout ||
		srv.WriteTimeout != webhook.DefaultWriteTimeout ||
		srv.IdleTimeout != webhook.DefaultIdleTimeout ||
		srv.MaxHeaderBytes != webhook.DefaultMaxHeaderBytes {
		t.Fatalf("timeouts: ReadHeader=%s Read=%s Write=%s Idle=%s MaxHeaderBytes=%d",
			srv.ReadHeaderTimeout, srv.ReadTimeout, srv.WriteTimeout, srv.IdleTimeout, srv.MaxHeaderBytes)
	}
	if srv.BaseContext == nil {
		t.Fatal("BaseContext is nil")
	}
	got := srv.BaseContext(nil)
	if got == nil {
		t.Fatal("BaseContext() is nil")
	}
	if err := got.Err(); err != nil {
		t.Fatalf("BaseContext() already done: %v", err)
	}
}
