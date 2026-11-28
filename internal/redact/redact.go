// Package redact masks secret header values before they leave postkeepd's
// API. A Redactor always masks the built-in DefaultHeaders; WithHeaders only
// adds names, so the defaults can never be removed (PK-74).
//
// This is an internal helper with no public API commitment: postkeepd is its
// only caller, and the root postkeep package never serves HTTP.
package redact

import (
	"strings"
)

// HeaderValue is the fixed marker substituted for secret header values in
// API responses. Header names are left unchanged.
const HeaderValue = "[redacted]"

// hubSignatureSuffix is substituted for the secret part of an
// X-Hub-Signature-* value, after a visible algorithm prefix.
const hubSignatureSuffix = "****"

// defaultHeaders are the built-in secret header names, in documentation
// order. X-Hub-Signature and every X-Hub-Signature-* header are always
// redacted too (see isHubSignature), so X-Hub-Signature-256 is listed for
// completeness.
var defaultHeaders = []string{
	"Authorization",
	"Proxy-Authorization",
	"Cookie",
	"Postkeep-Signature",
	"Set-Cookie",
	"X-Api-Key",
	"X-Hub-Signature-256",
	"X-Gitlab-Token",
	"Stripe-Signature",
}

// DefaultHeaders returns a copy of the built-in redacted header names.
func DefaultHeaders() []string {
	return append([]string(nil), defaultHeaders...)
}

// hubSignatureValuePrefixes are the algorithm prefixes kept visible when
// redacting X-Hub-Signature-* values (matched case-insensitively, original
// spelling preserved). This matches the UI masking from PK-42.
var hubSignatureValuePrefixes = []string{
	"sha256=",
	"sha1=",
	"sha512=",
	"md5=",
}

// Redactor masks secret header values. The zero value and a nil *Redactor
// both redact only the defaults. A Redactor is immutable after New and safe
// for concurrent use.
type Redactor struct {
	names map[string]struct{} // lower-case header names
}

// Option configures a Redactor.
type Option func(*Redactor)

// WithHeaders adds header names whose values are redacted, on top of the
// defaults. Names match case-insensitively; surrounding space is trimmed and
// empty names are ignored. There is no way to remove a default.
func WithHeaders(names ...string) Option {
	return func(r *Redactor) {
		for _, n := range names {
			if n = strings.ToLower(strings.TrimSpace(n)); n != "" {
				r.names[n] = struct{}{}
			}
		}
	}
}

// New returns a Redactor that masks the defaults plus any WithHeaders names.
func New(opts ...Option) *Redactor {
	r := &Redactor{names: make(map[string]struct{}, len(defaultHeaders))}
	for _, n := range defaultHeaders {
		r.names[strings.ToLower(n)] = struct{}{}
	}
	for _, o := range opts {
		o(r)
	}
	return r
}

// defaultRedactor serves nil and zero-value receivers. It is never mutated.
var defaultRedactor = New()

func (r *Redactor) set() map[string]struct{} {
	if r == nil || r.names == nil {
		return defaultRedactor.names
	}
	return r.names
}

// Headers returns a copy of h with secret header values replaced by
// HeaderValue. X-Hub-Signature and X-Hub-Signature-* values keep a visible
// algorithm prefix (for example sha256=****). Names are matched
// case-insensitively and keep their original spelling. The input map is not
// modified; a nil input becomes an empty map. This is an API response-layer
// transform only: stored events are left as they arrived.
func (r *Redactor) Headers(h map[string]string) map[string]string {
	out := make(map[string]string, len(h))
	for k, v := range h {
		out[k] = r.value(k, v)
	}
	return out
}

// OptionalHeaders is like Headers but returns nil for a nil or empty input,
// for fields that are omitted from JSON when empty (routing rule headers).
func (r *Redactor) OptionalHeaders(h map[string]string) map[string]string {
	if len(h) == 0 {
		return h
	}
	return r.Headers(h)
}

func (r *Redactor) value(name, value string) string {
	if isHubSignature(name) {
		return hubSignatureValue(value)
	}
	if _, ok := r.set()[strings.ToLower(name)]; ok {
		return HeaderValue
	}
	return value
}

func hubSignatureValue(value string) string {
	lower := strings.ToLower(value)
	for _, p := range hubSignatureValuePrefixes {
		if strings.HasPrefix(lower, p) {
			return value[:len(p)] + hubSignatureSuffix
		}
	}
	return hubSignatureSuffix
}

func isHubSignature(name string) bool {
	lower := strings.ToLower(name)
	return lower == "x-hub-signature" || strings.HasPrefix(lower, "x-hub-signature-")
}
