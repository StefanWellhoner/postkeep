package redact

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
)

func TestHeaders(t *testing.T) {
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
				"Authorization":       HeaderValue,
				"Proxy-Authorization": HeaderValue,
				"Cookie":              HeaderValue,
				"Postkeep-Signature":  HeaderValue,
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
				"authorization":       HeaderValue,
				"PROXY-AUTHORIZATION": HeaderValue,
				"COOKIE":              HeaderValue,
				"postkeep-signature":  HeaderValue,
				"AUTHORIZATION":       HeaderValue,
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
				"Cookie":              HeaderValue,
				"Authorization":       HeaderValue,
				"Proxy-Authorization": HeaderValue,
			},
		},
		{
			name: "non-secret headers unchanged",
			in: map[string]string{
				"Content-Type":     "application/json",
				"X-GitHub-Event":   "push",
				"X-Authorization":  "not-the-auth-header",
				"X-Hub-Signatures": "not-the-hub-header",
			},
			want: map[string]string{
				"Content-Type":     "application/json",
				"X-GitHub-Event":   "push",
				"X-Authorization":  "not-the-auth-header",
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
			got := New().Headers(tt.in)
			if !maps.Equal(got, tt.want) {
				t.Fatalf("Headers = %#v, want %#v", got, tt.want)
			}
			if !maps.Equal(tt.in, orig) {
				t.Fatalf("input mutated: %#v, was %#v", tt.in, orig)
			}
		})
	}
}

func TestHubSignatureHeaders(t *testing.T) {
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
				"Authorization":       HeaderValue,
				"Cookie":              HeaderValue,
				"X-Hub-Signature-256": "sha256=****",
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orig := maps.Clone(tt.in)
			got := New().Headers(tt.in)
			if !maps.Equal(got, tt.want) {
				t.Fatalf("Headers = %#v, want %#v", got, tt.want)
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
	if value == HeaderValue || value == hubSignatureSuffix {
		return ""
	}
	return value
}

func TestHeadersJSONOmitsSecrets(t *testing.T) {
	secrets := []string{"Bearer leak-me-auth", "Basic leak-me-proxy", "session=leak-me-cookie", "leak-me-sig", "sha256=leak-me-hub-sig"}
	in := map[string]string{
		"AuThOrIzAtIoN":       secrets[0],
		"proxy-authorization": secrets[1],
		"cookie":              secrets[2],
		"POSTKEEP-SIGNATURE":  secrets[3],
		"X-Hub-Signature-256": secrets[4],
		"X-Extra":             "ok",
	}
	raw, err := json.Marshal(New().Headers(in))
	if err != nil {
		t.Fatal(err)
	}
	body := string(raw)
	for _, s := range secrets {
		if strings.Contains(body, s) {
			t.Fatalf("secret %q leaked in JSON: %s", s, body)
		}
	}
	if !strings.Contains(body, HeaderValue) {
		t.Fatalf("missing %s marker: %s", HeaderValue, body)
	}
	if !strings.Contains(body, "sha256=****") {
		t.Fatalf("missing sha256=**** marker: %s", body)
	}
}

func TestDefaultHeaders(t *testing.T) {
	want := []string{
		"Authorization", "Proxy-Authorization", "Cookie", "Postkeep-Signature",
		"Set-Cookie", "X-Api-Key", "X-Hub-Signature-256", "X-Gitlab-Token", "Stripe-Signature",
	}
	got := DefaultHeaders()
	if !slices.Equal(got, want) {
		t.Fatalf("DefaultHeaders = %v, want %v", got, want)
	}
	got[0] = "mutated"
	if DefaultHeaders()[0] != "Authorization" {
		t.Fatal("DefaultHeaders returned shared backing storage")
	}
}

// secretValue is the raw value every table below must never leak.
const secretValue = "leak-me-9f2c"

func TestEveryDefaultHeaderIsRedacted(t *testing.T) {
	// Hub signature headers keep their algorithm prefix, so they have a
	// separate expectation; every other default is fully masked.
	for _, name := range DefaultHeaders() {
		hub := isHubSignature(name)
		for _, spelling := range []string{name, strings.ToLower(name), strings.ToUpper(name)} {
			t.Run(spelling, func(t *testing.T) {
				value := secretValue
				want := HeaderValue
				if hub {
					value = "sha256=" + secretValue
					want = "sha256=" + hubSignatureSuffix
				}
				got := New().Headers(map[string]string{spelling: value, "X-Request-Id": "abc"})
				if got[spelling] != want {
					t.Fatalf("%s = %q, want %q", spelling, got[spelling], want)
				}
				if got["X-Request-Id"] != "abc" {
					t.Fatalf("X-Request-Id changed: %q", got["X-Request-Id"])
				}
				assertNoLeak(t, got)
			})
		}
	}
}

func TestNewDefaultHeaderValues(t *testing.T) {
	// Shapes of real sender values: Stripe sends "t=<unix>,v1=<hex>",
	// GitLab sends the shared token verbatim, and Set-Cookie carries
	// attributes after the secret.
	tests := []struct {
		name, header, value string
	}{
		{"stripe signature", "Stripe-Signature", "t=1700000000,v1=" + secretValue},
		{"gitlab token", "X-Gitlab-Token", secretValue},
		{"api key", "X-Api-Key", secretValue},
		{"set-cookie with attributes", "Set-Cookie", "sid=" + secretValue + "; Path=/; HttpOnly"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := New().Headers(map[string]string{tt.header: tt.value})
			if got[tt.header] != HeaderValue {
				t.Fatalf("%s = %q, want %q", tt.header, got[tt.header], HeaderValue)
			}
		})
	}
}

func TestWithHeaders(t *testing.T) {
	tests := []struct {
		name  string
		extra []string
		in    map[string]string
		want  map[string]string
	}{
		{
			name:  "added header is redacted",
			extra: []string{"X-Custom-Secret"},
			in:    map[string]string{"X-Custom-Secret": secretValue, "X-Other": "ok"},
			want:  map[string]string{"X-Custom-Secret": HeaderValue, "X-Other": "ok"},
		},
		{
			name:  "mixed-case configured name matches any spelling",
			extra: []string{"x-CuStOm-SeCrEt"},
			in: map[string]string{
				"X-Custom-Secret": secretValue,
				"x-custom-secret": secretValue,
				"X-CUSTOM-SECRET": secretValue,
			},
			want: map[string]string{
				"X-Custom-Secret": HeaderValue,
				"x-custom-secret": HeaderValue,
				"X-CUSTOM-SECRET": HeaderValue,
			},
		},
		{
			name:  "mixed-case stored name matches configured name",
			extra: []string{"X-Custom-Secret"},
			in:    map[string]string{"x-CUSTOM-secret": secretValue},
			want:  map[string]string{"x-CUSTOM-secret": HeaderValue},
		},
		{
			name:  "space is trimmed and empty names are ignored",
			extra: []string{"  X-Padded  ", "", "   "},
			in:    map[string]string{"X-Padded": secretValue, "": "empty-name-stays"},
			want:  map[string]string{"X-Padded": HeaderValue, "": "empty-name-stays"},
		},
		{
			name:  "defaults still redacted when names are added",
			extra: []string{"X-Custom-Secret"},
			in: map[string]string{
				"Authorization": secretValue, "cookie": secretValue,
				"STRIPE-SIGNATURE": secretValue, "X-Custom-Secret": secretValue,
			},
			want: map[string]string{
				"Authorization": HeaderValue, "cookie": HeaderValue,
				"STRIPE-SIGNATURE": HeaderValue, "X-Custom-Secret": HeaderValue,
			},
		},
		{
			name:  "adding a default again changes nothing",
			extra: []string{"authorization", "COOKIE"},
			in:    map[string]string{"Authorization": secretValue, "Cookie": secretValue},
			want:  map[string]string{"Authorization": HeaderValue, "Cookie": HeaderValue},
		},
		{
			name:  "hub signature keeps its prefix even when added again",
			extra: []string{"X-Hub-Signature-256"},
			in:    map[string]string{"X-Hub-Signature-256": "sha256=" + secretValue},
			want:  map[string]string{"X-Hub-Signature-256": "sha256=" + hubSignatureSuffix},
		},
		{
			name:  "no extras behaves like the defaults",
			extra: nil,
			in:    map[string]string{"X-Custom-Secret": "visible", "Authorization": secretValue},
			want:  map[string]string{"X-Custom-Secret": "visible", "Authorization": HeaderValue},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := New(WithHeaders(tt.extra...)).Headers(tt.in)
			if !maps.Equal(got, tt.want) {
				t.Fatalf("Headers = %#v, want %#v", got, tt.want)
			}
			for k, v := range got {
				if k != "" && v != HeaderValue && strings.Contains(v, secretValue) && !isHubSignature(k) {
					t.Fatalf("secret leaked in %s: %q", k, v)
				}
			}
		})
	}
}

func TestWithHeadersIsAddOnly(t *testing.T) {
	// Options compose, and no option or input can shrink the default set.
	r := New(WithHeaders("X-One"), WithHeaders("X-Two"), WithHeaders())
	in := map[string]string{"X-One": secretValue, "X-Two": secretValue}
	for _, d := range DefaultHeaders() {
		if !isHubSignature(d) {
			in[d] = secretValue
		}
	}
	got := r.Headers(in)
	for k, v := range got {
		if v != HeaderValue {
			t.Fatalf("%s = %q, want %q", k, v, HeaderValue)
		}
	}
	// A WithHeaders slice mutated after New must not change the Redactor.
	names := []string{"X-Late"}
	r = New(WithHeaders(names...))
	names[0] = "X-Other"
	got = r.Headers(map[string]string{"X-Late": secretValue, "X-Other": "ok"})
	if got["X-Late"] != HeaderValue || got["X-Other"] != "ok" {
		t.Fatalf("redactor changed after construction: %#v", got)
	}
}

func TestNilAndZeroRedactorUseDefaults(t *testing.T) {
	in := map[string]string{"Authorization": secretValue, "X-Gitlab-Token": secretValue, "X-Other": "ok"}
	want := map[string]string{"Authorization": HeaderValue, "X-Gitlab-Token": HeaderValue, "X-Other": "ok"}
	var nilRedactor *Redactor
	for name, r := range map[string]*Redactor{"nil": nilRedactor, "zero": {}} {
		t.Run(name, func(t *testing.T) {
			if got := r.Headers(in); !maps.Equal(got, want) {
				t.Fatalf("Headers = %#v, want %#v", got, want)
			}
		})
	}
}

func TestOptionalHeaders(t *testing.T) {
	r := New()
	if got := r.OptionalHeaders(nil); got != nil {
		t.Fatalf("nil input = %#v, want nil", got)
	}
	if got := r.OptionalHeaders(map[string]string{}); got == nil || len(got) != 0 {
		t.Fatalf("empty input = %#v, want empty non-nil", got)
	}
	got := r.OptionalHeaders(map[string]string{"x-gitlab-token": secretValue, "X-GitHub-Event": "push"})
	want := map[string]string{"x-gitlab-token": HeaderValue, "X-GitHub-Event": "push"}
	if !maps.Equal(got, want) {
		t.Fatalf("OptionalHeaders = %#v, want %#v", got, want)
	}
}

func assertNoLeak(t *testing.T, got map[string]string) {
	t.Helper()
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), secretValue) {
		t.Fatalf("secret leaked in JSON: %s", raw)
	}
}
