package main

import "strings"

// redactedHeaderValue is the fixed marker substituted for secret header
// values in API responses. Header names are left unchanged.
const redactedHeaderValue = "[redacted]"

// redactedSecretSuffix is substituted for the secret part of an
// X-Hub-Signature-* value, after a visible algorithm prefix.
const redactedSecretSuffix = "****"

// secretHeaderNames are the inbound headers whose values must never leave
// the API. Comparison is case-insensitive; the stored name is preserved.
var secretHeaderNames = map[string]struct{}{
	"authorization":       {},
	"proxy-authorization": {},
	"cookie":              {},
	"postkeep-signature":  {},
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

// redactHeaders returns a copy of h with secret header values replaced by
// redactedHeaderValue. X-Hub-Signature and X-Hub-Signature-* values keep a
// visible algorithm prefix (for example sha256=****). Names are matched
// case-insensitively. The input map is not modified; a nil input becomes an
// empty map. This is an API response-layer transform only -- stored events
// are left as they arrived.
func redactHeaders(h map[string]string) map[string]string {
	out := make(map[string]string, len(h))
	for k, v := range h {
		out[k] = redactHeaderValue(k, v)
	}
	return out
}

func redactHeaderValue(name, value string) string {
	if isHubSignatureHeader(name) {
		return redactHubSignatureValue(value)
	}
	if isSecretHeader(name) {
		return redactedHeaderValue
	}
	return value
}

func redactHubSignatureValue(value string) string {
	lower := strings.ToLower(value)
	for _, p := range hubSignatureValuePrefixes {
		if strings.HasPrefix(lower, p) {
			return value[:len(p)] + redactedSecretSuffix
		}
	}
	return redactedSecretSuffix
}

func isSecretHeader(name string) bool {
	lower := strings.ToLower(name)
	if _, ok := secretHeaderNames[lower]; ok {
		return true
	}
	return isHubSignatureHeader(name)
}

func isHubSignatureHeader(name string) bool {
	lower := strings.ToLower(name)
	return lower == "x-hub-signature" || strings.HasPrefix(lower, "x-hub-signature-")
}
