package forward

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

// Defaults applied when the matching Target field is zero.
const (
	DefaultMethod           = http.MethodPost
	DefaultTimeout          = 30 * time.Second
	DefaultMaxResponseBytes = 64 << 10 // 64 KiB
)

// KindPrefix prefixes the job kind each Target registers (KindPrefix+Name).
const KindPrefix = "forward."

// UserAgent is sent when the Target does not configure User-Agent.
const UserAgent = "postkeep-forward/1"

// ErrInvalidTarget wraps every Target validation error.
var ErrInvalidTarget = errors.New("forward: invalid target")

// Target is one operator-configured HTTP destination.
type Target struct {
	// Name identifies the target; the job kind is KindPrefix+Name.
	Name string
	// URL is the absolute http or https URL requests are sent to. It must
	// not carry credentials (use Headers) or a fragment.
	URL string
	// Method is POST, PUT or PATCH. Empty means DefaultMethod.
	Method string
	// Headers are the only request headers sent besides those the HTTP
	// client sets itself (Host, Content-Length, ...). Hop-by-hop and
	// transport headers are rejected.
	Headers map[string]string
	// Timeout bounds the whole request including reading the response.
	// Zero means DefaultTimeout.
	Timeout time.Duration
	// MaxResponseBytes caps how much of the response body is read and kept.
	// Zero means DefaultMaxResponseBytes.
	MaxResponseBytes int64
	// AllowPrivateNetworks permits loopback, private, link-local and other
	// non-public destinations (trusted home-lab targets). Off by default.
	AllowPrivateNetworks bool
}

// Kind is the job kind a Forwarder for t is registered under.
func (t Target) Kind() string { return KindPrefix + t.Name }

var allowedMethods = map[string]bool{http.MethodPost: true, http.MethodPut: true, http.MethodPatch: true}

// forbiddenHeaders are hop-by-hop or transport-owned headers that a Target
// may not configure (canonical form).
var forbiddenHeaders = map[string]bool{
	"Connection":          true,
	"Keep-Alive":          true,
	"Proxy-Authenticate":  true,
	"Proxy-Authorization": true,
	"Proxy-Connection":    true,
	"Te":                  true,
	"Trailer":             true,
	"Transfer-Encoding":   true,
	"Upgrade":             true,
	"Host":                true,
	"Content-Length":      true,
}

// Validate reports whether t is usable, without applying defaults. Errors
// wrap ErrInvalidTarget.
func (t Target) Validate() error {
	_, err := t.normalize()
	return err
}

// normalize validates t and returns a copy with defaults applied and
// canonical header names.
func (t Target) normalize() (Target, error) {
	bad := func(format string, a ...any) (Target, error) {
		return Target{}, fmt.Errorf("%w %q: %s", ErrInvalidTarget, t.Name, fmt.Sprintf(format, a...))
	}
	if t.Name == "" || strings.ContainsAny(t.Name, " /\t\r\n") {
		return bad("name must be non-empty without spaces or '/'")
	}
	u, err := url.Parse(t.URL)
	if err != nil {
		// Never echo the parse error: *url.Error repeats the whole input,
		// and the inner error can quote parts of it (a port, an escape),
		// which may carry a token.
		return bad("url is malformed")
	}
	if !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") {
		return bad("url must be an absolute http or https URL")
	}
	if u.Hostname() == "" {
		return bad("url has no host")
	}
	if u.User != nil {
		return bad("url must not contain credentials; configure an Authorization header instead")
	}
	if u.Fragment != "" {
		return bad("url must not contain a fragment")
	}
	if !t.AllowPrivateNetworks {
		if ip, err := netip.ParseAddr(u.Hostname()); err == nil && blockedAddr(ip) {
			return bad("url host %s is a private-network address; set allow_private_networks to opt in", ip)
		}
		if strings.EqualFold(u.Hostname(), "localhost") {
			return bad("url host localhost is a private-network address; set allow_private_networks to opt in")
		}
	}
	if t.Method == "" {
		t.Method = DefaultMethod
	}
	t.Method = strings.ToUpper(t.Method)
	if !allowedMethods[t.Method] {
		return bad("method %s not allowed (POST, PUT or PATCH)", t.Method)
	}
	hdr := make(map[string]string, len(t.Headers))
	for k, v := range t.Headers {
		if !validHeaderName(k) {
			return bad("invalid header name %q", k)
		}
		if strings.ContainsAny(v, "\r\n\x00") {
			return bad("header %s: value contains a control character", k)
		}
		ck := http.CanonicalHeaderKey(k)
		if forbiddenHeaders[ck] {
			return bad("header %s is hop-by-hop or set by the HTTP client", ck)
		}
		if _, dup := hdr[ck]; dup {
			return bad("header %s configured twice", ck)
		}
		hdr[ck] = v
	}
	t.Headers = hdr
	switch {
	case t.Timeout < 0:
		return bad("timeout must be >= 0")
	case t.Timeout == 0:
		t.Timeout = DefaultTimeout
	}
	switch {
	case t.MaxResponseBytes < 0:
		return bad("max_response_bytes must be >= 0")
	case t.MaxResponseBytes == 0:
		t.MaxResponseBytes = DefaultMaxResponseBytes
	}
	t.URL = u.String()
	return t, nil
}

// validHeaderName reports whether s is an RFC 9110 token.
func validHeaderName(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r > 0x7e || r <= ' ' || strings.ContainsRune(`"(),/:;<=>?@[\]{}`, r) {
			return false
		}
	}
	return true
}
