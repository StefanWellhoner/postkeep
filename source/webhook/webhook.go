package webhook

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

const (
	// SignatureHeader is the request header that carries a signed timestamp
	// and one or more HMAC-SHA256 signatures:
	//
	//	Postkeep-Signature: t=<unix seconds>,v1=<hex>
	//
	// v1 is the lowercase hex HMAC-SHA256 of t + "." + raw body, keyed
	// with the endpoint secret. Multiple v1 values are allowed (secret
	// rotation). Unknown keys are ignored.
	SignatureHeader = "Postkeep-Signature"
	// DefaultSignatureTolerance is the allowed |now - t| window used when
	// Config.SignatureTolerance is zero.
	DefaultSignatureTolerance = 5 * time.Minute
	// DefaultName is the Source name used when Config.Name is empty.
	DefaultName = "webhook"
	// DefaultMaxBodyBytes is the read limit used when Config.MaxBodyBytes is 0.
	DefaultMaxBodyBytes = 1 << 20 // 1 MiB
	// DefaultMaxConcurrent caps how many /in/ requests may run at once.
	// Extra requests get 503 and Retry-After. Zero MaxConcurrent uses this.
	DefaultMaxConcurrent = 16
	// DefaultBodyTimeout is the per-request body read deadline on /in/.
	// Zero BodyTimeout uses this.
	DefaultBodyTimeout = 10 * time.Second
	// DefaultRetryAfter is sent with 503 when the ingest semaphore is full.
	DefaultRetryAfter = 5 * time.Second
	// maxSignatureV1 caps how many v1 values parseSignature will accept.
	// More than this makes the header malformed.
	maxSignatureV1 = 8
	// MethodKey and PathKey are the reserved header keys for the request
	// method and path in the stored event.
	MethodKey = ":method"
	PathKey   = ":path"

	// Server timeouts and header cap applied by [HTTPServer] and postkeepd.
	DefaultReadHeaderTimeout = 10 * time.Second
	DefaultReadTimeout       = 10 * time.Second
	DefaultWriteTimeout      = 10 * time.Second
	DefaultIdleTimeout       = 60 * time.Second
	DefaultMaxHeaderBytes    = 64 << 10 // 64 KiB
)

// Endpoint is one named input, reachable at /in/{Name}.
type Endpoint struct {
	Name string
	// Secret enables HMAC-SHA256 signature checks on Postkeep-Signature.
	// Empty means open.
	Secret string
	// DedupeHeader names the request header whose value becomes
	// Event.DedupeKey. Empty means no dedupe key.
	DedupeHeader string
}

// Config configures a webhook Source.
type Config struct {
	// Name is the Source name and the stored Event.Source. Default "webhook".
	Name string
	// Addr is the listen address used by Run, e.g. ":8080".
	Addr string
	// Endpoints are the named inputs. Names must be unique and non-empty.
	Endpoints []Endpoint
	// MaxBodyBytes caps how much of a request body is read. Zero means
	// DefaultMaxBodyBytes; negative disables the limit. The store's own body
	// cap still applies.
	MaxBodyBytes int64
	// BodyTimeout is the per-request body read deadline at /in/{name},
	// applied with http.ResponseController.SetReadDeadline. Zero means
	// DefaultBodyTimeout.
	BodyTimeout time.Duration
	// MaxConcurrent caps concurrent /in/ handlers. Zero means
	// DefaultMaxConcurrent.
	MaxConcurrent int
	// SignatureTolerance is the allowed |now - t| window for signed
	// requests. Zero or negative means DefaultSignatureTolerance.
	SignatureTolerance time.Duration
	// Now, if set, is used instead of time.Now when checking the
	// signature timestamp window. Tests inject a clock here.
	Now func() time.Time
	// Logger receives debug logs for signature rejections and for
	// rejected oversized requests. The zero value logs nothing.
	// Signature rejection reasons are "malformed", "out of window",
	// or "MAC mismatch". The secret, MAC and body are never logged.
	Logger zerolog.Logger
}

// Source is the webhook input. It implements source.Source.
type Source struct {
	name        string
	addr        string
	maxBody     int64
	bodyTimeout time.Duration
	tolerance   time.Duration
	now         func() time.Time
	log         zerolog.Logger
	retryAfter  string
	ingestSem   chan struct{}
	endpoints   map[string]Endpoint
}

var _ source.Source = (*Source)(nil)

// New validates cfg and returns a Source.
func New(cfg Config) (*Source, error) {
	s := &Source{name: cfg.Name, addr: cfg.Addr, maxBody: cfg.MaxBodyBytes, endpoints: map[string]Endpoint{}, log: cfg.Logger}
	if s.name == "" {
		s.name = DefaultName
	}
	if s.maxBody == 0 {
		s.maxBody = DefaultMaxBodyBytes
	}
	s.bodyTimeout = cfg.BodyTimeout
	if s.bodyTimeout == 0 {
		s.bodyTimeout = DefaultBodyTimeout
	}
	s.tolerance = cfg.SignatureTolerance
	if s.tolerance <= 0 {
		s.tolerance = DefaultSignatureTolerance
	}
	s.now = cfg.Now
	if s.now == nil {
		s.now = time.Now
	}
	s.log = cfg.Logger
	n := cfg.MaxConcurrent
	if n <= 0 {
		n = DefaultMaxConcurrent
	}
	s.ingestSem = make(chan struct{}, n)
	s.retryAfter = strconv.Itoa(int(DefaultRetryAfter / time.Second))
	for _, ep := range cfg.Endpoints {
		if ep.Name == "" || strings.Contains(ep.Name, "/") {
			return nil, fmt.Errorf("webhook: invalid endpoint name %q", ep.Name)
		}
		if _, dup := s.endpoints[ep.Name]; dup {
			return nil, fmt.Errorf("webhook: duplicate endpoint %q", ep.Name)
		}
		s.endpoints[ep.Name] = ep
	}
	return s, nil
}

// Name returns the Source name.
func (s *Source) Name() string { return s.name }

// HTTPServer returns an http.Server with Postkeep's ingest-hardening
// timeouts and header cap (PK-75). The caller may set Handler, Addr,
// BaseContext, and similar fields on the result.
func HTTPServer(h http.Handler) *http.Server {
	return &http.Server{
		Handler:           h,
		ReadHeaderTimeout: DefaultReadHeaderTimeout,
		ReadTimeout:       DefaultReadTimeout,
		WriteTimeout:      DefaultWriteTimeout,
		IdleTimeout:       DefaultIdleTimeout,
		MaxHeaderBytes:    DefaultMaxHeaderBytes,
	}
}

// Run serves Handler(in) on Config.Addr until ctx is cancelled, then shuts
// the server down gracefully. It returns nil on clean shutdown.
func (s *Source) Run(ctx context.Context, in source.Ingester) error {
	ln, err := net.Listen("tcp", s.addr)
	if err != nil {
		return fmt.Errorf("webhook: listen: %w", err)
	}
	return s.Serve(ctx, ln, in)
}

// Serve is Run on an existing listener. It closes ln.
func (s *Source) Serve(ctx context.Context, ln net.Listener, in source.Ingester) error {
	srv := HTTPServer(s.Handler(in))
	srv.BaseContext = func(net.Listener) context.Context { return context.WithoutCancel(ctx) }
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case err := <-errc:
		return fmt.Errorf("webhook: serve: %w", err)
	case <-ctx.Done():
	}
	sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(sctx); err != nil {
		return fmt.Errorf("webhook: shutdown: %w", err)
	}
	if err := <-errc; err != nil && !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("webhook: serve: %w", err)
	}
	return nil
}

// Handler returns the HTTP handler serving POST /in/{name}, committing through in.
func (s *Source) Handler(in source.Ingester) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /in/{name}", func(w http.ResponseWriter, r *http.Request) { s.serve(w, r, in) })
	return mux
}

func (s *Source) serve(w http.ResponseWriter, r *http.Request, in source.Ingester) {
	ep, ok := s.endpoints[r.PathValue("name")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	var parsed parsedSignature
	if ep.Secret != "" {
		p, ok := parseSignature(r.Header.Get(SignatureHeader))
		if !ok {
			s.rejectSignature(w, ep.Name, rejectReasonMalformed)
			return
		}
		if !withinTolerance(s.now(), p.t, s.tolerance) {
			s.rejectSignature(w, ep.Name, rejectReasonOutOfWindow)
			return
		}
		parsed = p
	}
	select {
	case s.ingestSem <- struct{}{}:
		defer func() { <-s.ingestSem }()
	default:
		w.Header().Set("Retry-After", s.retryAfter)
		http.Error(w, "service unavailable", http.StatusServiceUnavailable)
		return
	}
	if s.bodyTimeout > 0 {
		_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(s.bodyTimeout))
	}
	var rd io.Reader = r.Body
	if s.maxBody > 0 {
		rd = http.MaxBytesReader(w, r.Body, s.maxBody)
	}
	body, err := io.ReadAll(rd)
	if err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
			return
		}
		http.Error(w, "read body", http.StatusBadRequest)
		return
	}
	if ep.Secret != "" && !validSignature(ep.Secret, body, parsed) {
		s.rejectSignature(w, ep.Name, rejectReasonMACMismatch)
		return
	}

	headers := make(map[string]string, len(r.Header)+2)
	for k, v := range r.Header {
		headers[k] = strings.Join(v, ", ")
	}
	headers[MethodKey] = r.Method
	headers[PathKey] = r.URL.Path
	ne := store.NewEvent{
		Source:      s.name,
		Endpoint:    ep.Name,
		ContentType: r.Header.Get("Content-Type"),
		Headers:     headers,
		Body:        body,
	}
	if ep.DedupeHeader != "" {
		ne.DedupeKey = r.Header.Get(ep.DedupeHeader)
	}

	acked := false
	_, err = source.Deliver(r.Context(), in, ne, func(_ context.Context, ev store.Event) error {
		acked = true
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusAccepted)
		return json.NewEncoder(w).Encode(map[string]int64{"event_id": ev.ID})
	})
	if err == nil || acked {
		// After the ack the event is committed; a write error is not
		// recoverable here.
		return
	}
	switch {
	case errors.Is(err, store.ErrInvalidInput):
		s.log.Debug().Err(err).Msg("webhook ingest rejected: invalid input")
		http.Error(w, "invalid input", http.StatusBadRequest)
	case errors.Is(err, store.ErrBodyTooLarge), errors.Is(err, store.ErrHeadersTooLarge):
		s.log.Debug().Err(err).Msg("webhook ingest rejected: too large")
		http.Error(w, "body too large", http.StatusRequestEntityTooLarge)
	default:
		// Commit failed: no ack, the sender retries.
		http.Error(w, "commit failed", http.StatusInternalServerError)
	}
}

// parsedSignature is a Postkeep-Signature header after a lenient parse.
// t is the unix-seconds timestamp, tRaw is the exact t value from the
// header (used as the signed prefix), and v1 holds each successfully
// decoded v1 signature.
type parsedSignature struct {
	t    int64
	tRaw string
	v1   [][]byte
}

// parseSignature reads a Postkeep-Signature header of the form
// t=<unix>,v1=<hex>[,v1=<hex>][,<unknown>=...]. Unknown keys are ignored
// so later versions can add fields. Multiple t values, a missing or
// unparsable t (t must be digits only: no leading '+' or '-'), more
// than maxSignatureV1 v1 values, or no valid v1 make the header
// invalid. Invalid v1 values are skipped but still count toward the cap.
func parseSignature(header string) (parsedSignature, bool) {
	var out parsedSignature
	var haveT bool
	var v1Count int
	for _, part := range strings.Split(header, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		key, val, ok := strings.Cut(part, "=")
		if !ok {
			return parsedSignature{}, false
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		switch key {
		case "t":
			if haveT {
				return parsedSignature{}, false
			}
			n, ok := parseUnixSeconds(val)
			if !ok {
				return parsedSignature{}, false
			}
			haveT = true
			out.t = n
			out.tRaw = val
		case "v1":
			v1Count++
			if v1Count > maxSignatureV1 {
				return parsedSignature{}, false
			}
			sig, err := hex.DecodeString(val)
			if err != nil || len(sig) == 0 {
				continue
			}
			out.v1 = append(out.v1, sig)
		}
	}
	if !haveT || len(out.v1) == 0 {
		return parsedSignature{}, false
	}
	return out, true
}

// parseUnixSeconds parses t as a base-10 int64 of digits only.
// A leading '+', a leading '-', a float, or an overflow is rejected.
func parseUnixSeconds(val string) (int64, bool) {
	if val == "" {
		return 0, false
	}
	for i := 0; i < len(val); i++ {
		if val[i] < '0' || val[i] > '9' {
			return 0, false
		}
	}
	n, err := strconv.ParseInt(val, 10, 64)
	if err != nil {
		return 0, false
	}
	return n, true
}

func withinTolerance(now time.Time, unix int64, tol time.Duration) bool {
	d := now.Unix() - unix
	if d < 0 {
		d = -d
	}
	return d <= int64(tol/time.Second)
}

const (
	rejectReasonMalformed   = "malformed"
	rejectReasonOutOfWindow = "out of window"
	rejectReasonMACMismatch = "MAC mismatch"
)

func (s *Source) rejectSignature(w http.ResponseWriter, endpoint, reason string) {
	s.log.Debug().Str("endpoint", endpoint).Str("reason", reason).Msg("webhook signature rejected")
	http.Error(w, "invalid signature", http.StatusUnauthorized)
}

func validSignature(secret string, body []byte, p parsedSignature) bool {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(p.tRaw))
	m.Write([]byte("."))
	m.Write(body)
	sum := m.Sum(nil)
	ok := false
	for _, sig := range p.v1 {
		if hmac.Equal(sum, sig) {
			ok = true
		}
	}
	return ok
}
