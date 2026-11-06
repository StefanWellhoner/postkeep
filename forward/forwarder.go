package forward

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/rs/zerolog"
)

// Outcome errors, wrapped by Forwarder.Do so callers can use errors.Is.
var (
	// ErrRedirectRefused means the target answered 3xx; redirects are never
	// followed.
	ErrRedirectRefused = errors.New("forward: redirect refused")
	// ErrUnexpectedStatus means the target answered with a non-2xx,
	// non-3xx status.
	ErrUnexpectedStatus = errors.New("forward: unexpected status")
)

// Result describes one forwarding attempt. StatusCode is 0 when no response
// was received.
type Result struct {
	Target     string
	StatusCode int
	// Body is the response body, at most Target.MaxResponseBytes.
	Body      []byte
	Truncated bool
	Duration  time.Duration
}

// Forwarder sends event bodies to one Target. It is safe for concurrent use.
type Forwarder struct {
	t      Target
	client *http.Client
	log    zerolog.Logger

	// rewriteAddr, if set (tests only), replaces the host:port being
	// dialled, to simulate DNS answers without a resolver.
	rewriteAddr func(addr string) string
}

// New validates t, applies defaults and returns a Forwarder with its own
// hardened HTTP client: no proxy, no redirects, request timeout, and a
// dial-time private-network guard unless t.AllowPrivateNetworks.
func New(t Target, log zerolog.Logger) (*Forwarder, error) {
	nt, err := t.normalize()
	if err != nil {
		return nil, err
	}
	dialer := &net.Dialer{
		Timeout:   min(10*time.Second, nt.Timeout),
		KeepAlive: 30 * time.Second,
		Control:   dialControl(nt.AllowPrivateNetworks),
	}
	tr := &http.Transport{
		// Never use a proxy: it would dial on our behalf and bypass the
		// address guard, and could see the configured headers.
		Proxy:                 nil,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: nt.Timeout,
		MaxIdleConns:          4,
		IdleConnTimeout:       90 * time.Second,
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   nt.Timeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	f := &Forwarder{
		t:      nt,
		client: client,
		log:    log.With().Str("target", nt.Name).Logger(),
	}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if f.rewriteAddr != nil {
			addr = f.rewriteAddr(addr)
		}
		return dialer.DialContext(ctx, network, addr)
	}
	return f, nil
}

// Target returns the normalized Target (defaults applied).
func (f *Forwarder) Target() Target { return f.t }

// Kind is the job kind this Forwarder handles.
func (f *Forwarder) Kind() string { return f.t.Kind() }

// Do sends body to the target with the configured method and headers and
// classifies the response. A nil error means a 2xx response. ctx bounds
// the request together with Target.Timeout.
func (f *Forwarder) Do(ctx context.Context, body []byte) (Result, error) {
	res := Result{Target: f.t.Name}
	start := time.Now()

	req, err := http.NewRequestWithContext(ctx, f.t.Method, f.t.URL, bytes.NewReader(body))
	if err != nil {
		return res, fmt.Errorf("forward %s: build request: %w", f.t.Name, err)
	}
	for k, v := range f.t.Headers {
		req.Header.Set(k, v)
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", UserAgent)
	}

	resp, err := f.client.Do(req)
	if err != nil {
		res.Duration = time.Since(start)
		f.log.Debug().Ctx(ctx).Err(err).Dur("took", res.Duration).Msg("forward failed")
		return res, fmt.Errorf("forward %s: %w", f.t.Name, stripURL(err))
	}
	defer func() { _ = resp.Body.Close() }()
	res.StatusCode = resp.StatusCode

	b, rerr := io.ReadAll(io.LimitReader(resp.Body, f.t.MaxResponseBytes+1))
	if int64(len(b)) > f.t.MaxResponseBytes {
		b, res.Truncated = b[:f.t.MaxResponseBytes], true
	}
	res.Body = b
	res.Duration = time.Since(start)

	ev := f.log.Debug().Ctx(ctx).Int("status", resp.StatusCode).Dur("took", res.Duration).Bool("truncated", res.Truncated)
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		if rerr != nil {
			// Delivery is confirmed by the status; a broken body read only
			// loses output, so it does not fail the attempt.
			ev = ev.AnErr("read_err", rerr)
		}
		ev.Msg("forwarded")
		return res, nil
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		ev.Msg("forward refused redirect")
		return res, fmt.Errorf("forward %s: %w: status %d", f.t.Name, ErrRedirectRefused, resp.StatusCode)
	default:
		ev.Msg("forward got non-2xx")
		return res, fmt.Errorf("forward %s: %w: status %d", f.t.Name, ErrUnexpectedStatus, resp.StatusCode)
	}
}

// stripURL drops the request URL from a *url.Error so job errors (which
// are stored and shown in the UI) don't repeat a URL that may carry a
// secret in its query string. The wrapped cause is kept for errors.Is.
func stripURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s: %w", ue.Op, ue.Err)
	}
	return err
}
