package forward

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"go.opentelemetry.io/otel/metric"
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
	// secrets are URL parts (full URL, path, query) redacted from every
	// error before it is logged or returned.
	secrets []string

	// rewriteAddr, if set (tests only), replaces the host:port being
	// dialled, to simulate DNS answers without a resolver.
	rewriteAddr func(addr string) string

	latency    metric.Float64Histogram
	hasLatency bool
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
		t:       nt,
		client:  client,
		log:     log.With().Str("target", nt.Name).Logger(),
		secrets: urlSecrets(nt.URL),
	}
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		if f.rewriteAddr != nil {
			addr = f.rewriteAddr(addr)
		}
		return dialer.DialContext(ctx, network, addr)
	}
	return f, nil
}

// Target returns a copy of the normalized Target (defaults applied). Its
// Headers map is a fresh clone: changing it never affects f.
func (f *Forwarder) Target() Target {
	t := f.t
	t.Headers = maps.Clone(f.t.Headers)
	return t
}

// Kind is the job kind this Forwarder handles.
func (f *Forwarder) Kind() string { return f.t.Kind() }

// Do sends body to the target with the configured method and headers and
// classifies the response. A nil error means a 2xx response. ctx bounds
// the request together with Target.Timeout.
func (f *Forwarder) Do(ctx context.Context, body []byte) (res Result, err error) {
	res = Result{Target: f.t.Name}
	start := time.Now()
	defer func() {
		if res.Duration == 0 {
			res.Duration = time.Since(start)
		}
		f.observeAttempt(ctx, res, err)
	}()

	req, err := http.NewRequestWithContext(ctx, f.t.Method, f.t.URL, bytes.NewReader(body))
	if err != nil {
		return res, fmt.Errorf("forward %s: build request: %w", f.t.Name, f.sanitize(err))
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
		err = fmt.Errorf("forward %s: %w", f.t.Name, f.sanitize(err))
		f.log.Debug().Ctx(ctx).Err(err).Dur("took", res.Duration).Msg("forward failed")
		return res, err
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
			ev = ev.AnErr("read_err", f.sanitize(rerr))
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

// sanitize makes err safe to log, return and store as a job error, which
// the UI shows: it drops a *url.Error wrapper (it embeds the full request
// URL, query tokens included) and redacts any remaining copy of the
// target's URL, path or query. The cause stays reachable for errors.Is/As.
func (f *Forwarder) sanitize(err error) error {
	if err == nil {
		return nil
	}
	err = stripURL(err)
	msg := err.Error()
	red := msg
	for _, s := range f.secrets {
		red = strings.ReplaceAll(red, s, "[redacted]")
	}
	if red == msg {
		return err
	}
	return &redactedError{msg: red, err: err}
}

// redactedError replaces err's message with a redacted one.
type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }

// stripURL replaces a top-level *url.Error with "<op>: <cause>", keeping
// the cause wrapped for errors.Is/As.
func stripURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) && err == error(ue) { //nolint:errorlint // intentionally matches only an unwrapped top-level *url.Error
		return fmt.Errorf("%s: %w", ue.Op, ue.Err)
	}
	return err
}

// urlSecrets lists the parts of raw that must never appear in an error,
// longest first so the full URL is redacted before its pieces.
func urlSecrets(raw string) []string {
	u, err := url.Parse(raw)
	if err != nil {
		return []string{raw}
	}
	out := []string{raw, u.String()}
	if u.RawQuery != "" {
		out = append(out, u.RawQuery)
		for _, vs := range u.Query() {
			for _, v := range vs {
				if len(v) >= 4 {
					out = append(out, v, url.QueryEscape(v))
				}
			}
		}
	}
	for _, p := range []string{u.EscapedPath(), u.Path} {
		if len(p) > 1 {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b string) int { return len(b) - len(a) })
	return slices.Compact(out)
}
