package main

import "strings"

// redactedHeaderValue is the fixed marker substituted for secret header
// values in API responses. Header names are left unchanged.
const redactedHeaderValue = "[redacted]"

// secretHeaderNames are the inbound headers whose values must never leave
// the API. Comparison is case-insensitive; the stored name is preserved.
var secretHeaderNames = map[string]struct{}{
	"authorization":       {},
	"proxy-authorization": {},
	"cookie":              {},
	"postkeep-signature":  {},
}

// redactHeaders returns a copy of h with secret header values replaced by
// redactedHeaderValue. Names are matched case-insensitively. The input map
// is not modified; a nil input becomes an empty map. This is an API
// response-layer transform only -- stored events are left as they arrived.
func redactHeaders(h map[string]string) map[string]string {
	out := make(map[string]string, len(h))
	for k, v := range h {
		if isSecretHeader(k) {
			out[k] = redactedHeaderValue
			continue
		}
		out[k] = v
	}
	return out
}

func isSecretHeader(name string) bool {
	_, ok := secretHeaderNames[strings.ToLower(name)]
	return ok
}
