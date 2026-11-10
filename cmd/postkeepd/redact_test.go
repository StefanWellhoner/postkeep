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
				"Content-Type":    "application/json",
				"X-GitHub-Event":  "push",
				"X-Authorization": "not-the-auth-header",
				"Set-Cookie":      "should-stay",
			},
			want: map[string]string{
				"Content-Type":    "application/json",
				"X-GitHub-Event":  "push",
				"X-Authorization": "not-the-auth-header",
				"Set-Cookie":      "should-stay",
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

func TestRedactHeadersJSONOmitsSecrets(t *testing.T) {
	secrets := []string{"Bearer leak-me-auth", "Basic leak-me-proxy", "session=leak-me-cookie", "leak-me-sig"}
	in := map[string]string{
		"AuThOrIzAtIoN":       secrets[0],
		"proxy-authorization": secrets[1],
		"cookie":              secrets[2],
		"POSTKEEP-SIGNATURE":  secrets[3],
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
}
