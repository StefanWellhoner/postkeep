package main

import (
	"encoding/json"
	"maps"
	"strings"
	"testing"
)

func TestRedactHeaders(t *testing.T) {
	tests := []struct {
		name string
		in   map[string]string
		want map[string]string
	}{
		{
			name: "nil becomes empty",
			in:   nil,
			want: map[string]string{},
		},
		{
			name: "empty",
			in:   map[string]string{},
			want: map[string]string{},
		},
		{
			name: "canonical names",
			in: map[string]string{
				"Authorization":       "Bearer super-secret-token",
				"Proxy-Authorization": "Basic super-secret-proxy",
				"Cookie":              "session=super-secret-cookie",
				"Postkeep-Signature":  "super-secret-sig",
				"X-Request-Id":        "abc-123",
				":method":             "POST",
			},
			want: map[string]string{
				"Authorization":       redactedHeaderValue,
				"Proxy-Authorization": redactedHeaderValue,
				"Cookie":              redactedHeaderValue,
				"Postkeep-Signature":  redactedHeaderValue,
				"X-Request-Id":        "abc-123",
				":method":             "POST",
			},
		},
		{
			name: "mixed-case names keep original spelling",
			in: map[string]string{
				"authorization":       "Bearer mixed-auth",
				"PROXY-AUTHORIZATION": "Basic mixed-proxy",
				"COOKIE":              "sid=mixed-cookie",
				"postkeep-signature":  "mixed-sig",
				"AUTHORIZATION":       "Basic other-auth",
			},
			want: map[string]string{
				"authorization":       redactedHeaderValue,
				"PROXY-AUTHORIZATION": redactedHeaderValue,
				"COOKIE":              redactedHeaderValue,
				"postkeep-signature":  redactedHeaderValue,
				"AUTHORIZATION":       redactedHeaderValue,
			},
		},
		{
			name: "multi-value cookies already joined",
			in: map[string]string{
				"Cookie":              "a=1, b=2, c=super-secret-multi",
				"Authorization":       "Bearer one, Bearer two",
				"Proxy-Authorization": "Basic one, Basic two",
			},
			want: map[string]string{
				"Cookie":              redactedHeaderValue,
				"Authorization":       redactedHeaderValue,
				"Proxy-Authorization": redactedHeaderValue,
			},
		},
		{
			name: "non-secret headers unchanged",
			in: map[string]string{
				"Content-Type":     "application/json",
				"X-GitHub-Event":   "push",
				"X-Authorization":  "not-the-auth-header",
				"Set-Cookie":       "should-stay",
				"X-Hub-Signatures": "not-the-hub-header",
			},
			want: map[string]string{
				"Content-Type":     "application/json",
				"X-GitHub-Event":   "push",
				"X-Authorization":  "not-the-auth-header",
				"Set-Cookie":       "should-stay",
				"X-Hub-Signatures": "not-the-hub-header",
			},
		},
		{
			name: "hub signature variants keep algorithm prefix",
			in: map[string]string{
				"X-Hub-Signature":     "sha1=deadbeefcafebabe",
				"X-Hub-Signature-256": "sha256=abcdef0123456789",
				"X-Request-Id":        "abc-123",
			},
			want: map[string]string{
				"X-Hub-Signature":     "sha1=****",
				"X-Hub-Signature-256": "sha256=****",
				"X-Request-Id":        "abc-123",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orig := maps.Clone(tt.in)
			got := redactHeaders(tt.in)
			if !maps.Equal(got, tt.want) {
				t.Fatalf("redactHeaders = %#v, want %#v", got, tt.want)
			}
			if !maps.Equal(tt.in, orig) {
				t.Fatalf("input mutated: %#v, was %#v", tt.in, orig)
			}
		})
	}
}

func TestRedactHubSignatureHeaders(t *testing.T) {
	tests := []struct {
		name string
		in   map[string]string
		want map[string]string
	}{
		{
			name: "X-Hub-Signature sha1 prefix",
			in:   map[string]string{"X-Hub-Signature": "sha1=deadbeefcafebabe"},
			want: map[string]string{"X-Hub-Signature": "sha1=****"},
		},
		{
			name: "X-Hub-Signature-256 sha256 prefix",
			in:   map[string]string{"X-Hub-Signature-256": "sha256=abcdef0123456789"},
			want: map[string]string{"X-Hub-Signature-256": "sha256=****"},
		},
		{
			name: "mixed-case names and prefix spelling",
			in: map[string]string{
				"x-hub-signature":     "SHA1=AaBbCc",
				"X-HUB-SIGNATURE-256": "Sha256=DEFA",
			},
			want: map[string]string{
				"x-hub-signature":     "SHA1=****",
				"X-HUB-SIGNATURE-256": "Sha256=****",
			},
		},
		{
			name: "other X-Hub-Signature-* names",
			in: map[string]string{
				"X-Hub-Signature-512": "sha512=feedface",
				"X-Hub-Signature-MD5": "md5=001122",
			},
			want: map[string]string{
				"X-Hub-Signature-512": "sha512=****",
				"X-Hub-Signature-MD5": "md5=****",
			},
		},
		{
			name: "value without a known prefix is fully masked",
			in:   map[string]string{"X-Hub-Signature": "deadbeefcafebabe"},
			want: map[string]string{"X-Hub-Signature": "****"},
		},
		{
			name: "existing redactions stay [redacted]",
			in: map[string]string{
				"Authorization":       "Bearer still-secret",
				"Cookie":              "session=still-secret",
				"X-Hub-Signature-256": "sha256=still-secret",
			},
			want: map[string]string{
				"Authorization":       redactedHeaderValue,
				"Cookie":              redactedHeaderValue,
				"X-Hub-Signature-256": "sha256=****",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orig := maps.Clone(tt.in)
			got := redactHeaders(tt.in)
			if !maps.Equal(got, tt.want) {
				t.Fatalf("redactHeaders = %#v, want %#v", got, tt.want)
			}
			if !maps.Equal(tt.in, orig) {
				t.Fatalf("input mutated: %#v, was %#v", tt.in, orig)
			}
			raw, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			body := string(raw)
			for _, v := range orig {
				secret := hubSignatureSecret(v)
				if secret != "" && strings.Contains(body, secret) {
					t.Fatalf("secret %q leaked in JSON: %s", secret, body)
				}
			}
		})
	}
}

// hubSignatureSecret returns the portion of a header value that must not
// appear in the redacted JSON. A known algorithm prefix is excluded.
func hubSignatureSecret(value string) string {
	lower := strings.ToLower(value)
	for _, p := range hubSignatureValuePrefixes {
		if strings.HasPrefix(lower, p) {
			return value[len(p):]
		}
	}
	if value == redactedHeaderValue || value == redactedSecretSuffix {
		return ""
	}
	return value
}

func TestRedactHeadersJSONOmitsSecrets(t *testing.T) {
	secrets := []string{"Bearer leak-me-auth", "Basic leak-me-proxy", "session=leak-me-cookie", "leak-me-sig", "sha256=leak-me-hub-sig"}
	in := map[string]string{
		"AuThOrIzAtIoN":       secrets[0],
		"proxy-authorization": secrets[1],
		"cookie":              secrets[2],
		"POSTKEEP-SIGNATURE":  secrets[3],
		"X-Hub-Signature-256": secrets[4],
		"X-Extra":             "ok",
	}
	raw, err := json.Marshal(redactHeaders(in))
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	for _, s := range secrets {
		if strings.Contains(body, s) {
			t.Fatalf("secret %q leaked in JSON: %s", s, body)
		}
	}
	if !strings.Contains(body, redactedHeaderValue) {
		t.Fatalf("missing %s marker: %s", redactedHeaderValue, body)
	}
	if !strings.Contains(body, "sha256=****") {
		t.Fatalf("missing sha256=**** marker: %s", body)
	}
}
