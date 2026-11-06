package forward_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/forward"
)

func TestTargetValidate(t *testing.T) {
	ok := forward.Target{Name: "hook", URL: "https://example.com/hook?x=1"}
	tests := []struct {
		name    string
		mut     func(*forward.Target)
		wantErr string // "" = valid
	}{
		{name: "minimal https", mut: func(*forward.Target) {}},
		{name: "http with port and headers", mut: func(t *forward.Target) {
			t.URL = "http://example.com:8081/x"
			t.Method = "put"
			t.Headers = map[string]string{"authorization": "Bearer s", "Content-Type": "application/json"}
		}},
		{name: "private ip with opt-in", mut: func(t *forward.Target) { t.URL = "http://10.0.0.5/x"; t.AllowPrivateNetworks = true }},
		{name: "localhost with opt-in", mut: func(t *forward.Target) { t.URL = "http://localhost:9/x"; t.AllowPrivateNetworks = true }},

		{name: "empty name", mut: func(t *forward.Target) { t.Name = "" }, wantErr: "name"},
		{name: "name with slash", mut: func(t *forward.Target) { t.Name = "a/b" }, wantErr: "name"},
		{name: "relative url", mut: func(t *forward.Target) { t.URL = "/hook" }, wantErr: "absolute http or https"},
		{name: "scheme-less host", mut: func(t *forward.Target) { t.URL = "example.com/hook" }, wantErr: "absolute http or https"},
		{name: "ftp scheme", mut: func(t *forward.Target) { t.URL = "ftp://example.com/x" }, wantErr: "absolute http or https"},
		{name: "file scheme", mut: func(t *forward.Target) { t.URL = "file:///etc/passwd" }, wantErr: "absolute http or https"},
		{name: "no host", mut: func(t *forward.Target) { t.URL = "http:///x" }, wantErr: "no host"},
		{name: "unparseable", mut: func(t *forward.Target) { t.URL = "http://exa mple.com" }, wantErr: "url"},
		{name: "userinfo", mut: func(t *forward.Target) { t.URL = "https://u:p@example.com/" }, wantErr: "credentials"},
		{name: "fragment", mut: func(t *forward.Target) { t.URL = "https://example.com/#f" }, wantErr: "fragment"},
		{name: "loopback literal", mut: func(t *forward.Target) { t.URL = "http://127.0.0.1:8080/" }, wantErr: "private-network"},
		{name: "rfc1918 literal", mut: func(t *forward.Target) { t.URL = "http://192.168.1.10/" }, wantErr: "private-network"},
		{name: "metadata literal", mut: func(t *forward.Target) { t.URL = "http://169.254.169.254/latest" }, wantErr: "private-network"},
		{name: "ipv6 loopback", mut: func(t *forward.Target) { t.URL = "http://[::1]:80/" }, wantErr: "private-network"},
		{name: "mapped ipv4 loopback", mut: func(t *forward.Target) { t.URL = "http://[::ffff:127.0.0.1]/" }, wantErr: "private-network"},
		{name: "localhost", mut: func(t *forward.Target) { t.URL = "http://LOCALHOST/" }, wantErr: "private-network"},
		{name: "GET not allowed", mut: func(t *forward.Target) { t.Method = "GET" }, wantErr: "method"},
		{name: "connection header", mut: func(t *forward.Target) { t.Headers = map[string]string{"connection": "close"} }, wantErr: "hop-by-hop"},
		{name: "transfer-encoding header", mut: func(t *forward.Target) { t.Headers = map[string]string{"Transfer-Encoding": "chunked"} }, wantErr: "hop-by-hop"},
		{name: "proxy-authorization header", mut: func(t *forward.Target) { t.Headers = map[string]string{"Proxy-Authorization": "x"} }, wantErr: "hop-by-hop"},
		{name: "host header", mut: func(t *forward.Target) { t.Headers = map[string]string{"Host": "evil"} }, wantErr: "hop-by-hop"},
		{name: "bad header name", mut: func(t *forward.Target) { t.Headers = map[string]string{"X Bad": "1"} }, wantErr: "invalid header name"},
		{name: "crlf header value", mut: func(t *forward.Target) { t.Headers = map[string]string{"X-A": "1\r\nX-B: 2"} }, wantErr: "control character"},
		{name: "duplicate header case", mut: func(t *forward.Target) { t.Headers = map[string]string{"x-a": "1", "X-A": "2"} }, wantErr: "twice"},
		{name: "negative timeout", mut: func(t *forward.Target) { t.Timeout = -time.Second }, wantErr: "timeout"},
		{name: "negative max response", mut: func(t *forward.Target) { t.MaxResponseBytes = -1 }, wantErr: "max_response_bytes"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tg := ok
			tt.mut(&tg)
			err := tg.Validate()
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			if !errors.Is(err, forward.ErrInvalidTarget) || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("err = %v, want ErrInvalidTarget containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestNewAppliesDefaults(t *testing.T) {
	f, err := forward.New(forward.Target{Name: "d", URL: "https://example.com/", Headers: map[string]string{"x-token": "t"}}, nopLog)
	if err != nil {
		t.Fatal(err)
	}
	got := f.Target()
	if got.Method != forward.DefaultMethod || got.Timeout != forward.DefaultTimeout ||
		got.MaxResponseBytes != forward.DefaultMaxResponseBytes || got.Headers["X-Token"] != "t" {
		t.Fatalf("normalized target = %+v", got)
	}
	if f.Kind() != "forward.d" {
		t.Fatalf("kind = %q", f.Kind())
	}
}
