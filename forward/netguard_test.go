package forward

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"
)

func TestBlockedAddr(t *testing.T) {
	tests := []struct {
		ip      string
		blocked bool
	}{
		{"127.0.0.1", true},
		{"10.1.2.3", true},
		{"172.16.0.1", true},
		{"192.168.0.1", true},
		{"169.254.169.254", true},
		{"100.100.1.1", true},
		{"0.0.0.0", true},
		{"224.0.0.1", true},
		{"255.255.255.255", true},
		{"::1", true},
		{"::", true},
		{"fc00::1", true},
		{"fd12::1", true},
		{"fe80::1", true},
		{"::ffff:10.0.0.1", true},
		{"::ffff:127.0.0.1", true},
		{"2001:db8::1", true},
		{"1.1.1.1", false},
		{"8.8.8.8", false},
		{"93.184.216.34", false},
		{"2606:4700:4700::1111", false},
		{"::ffff:1.1.1.1", false},
	}
	for _, tt := range tests {
		if got := blockedAddr(netip.MustParseAddr(tt.ip)); got != tt.blocked {
			t.Errorf("blockedAddr(%s) = %v, want %v", tt.ip, got, tt.blocked)
		}
	}
}

// Acceptance (Parker, PK-34): a private-network destination is refused
// unless the operator opted in. The target uses a public-looking hostname
// whose "DNS answer" is loopback (as in DNS rebinding); the guard runs on
// the dialled IP, so the request never leaves.
func TestDialGuardBlocksPrivateResolution(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	loopback := srv.Listener.Addr().String()

	tests := []struct {
		name      string
		allow     bool
		wantBlock bool
	}{
		{"default blocks", false, true},
		{"opt-in allows", true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hits.Store(0)
			f, err := New(Target{Name: "rebind", URL: "http://hooks.example.com/x", AllowPrivateNetworks: tt.allow}, zerolog.Nop())
			if err != nil {
				t.Fatal(err)
			}
			f.rewriteAddr = func(string) string { return loopback }
			_, err = f.Do(context.Background(), []byte("x"))
			if tt.wantBlock {
				if !errors.Is(err, ErrBlockedAddress) || hits.Load() != 0 {
					t.Fatalf("err = %v, hits = %d", err, hits.Load())
				}
				return
			}
			if err != nil || hits.Load() != 1 {
				t.Fatalf("err = %v, hits = %d", err, hits.Load())
			}
		})
	}
}

func TestDialControlRejectsGarbage(t *testing.T) {
	if err := dialControl(false)("tcp", "not-an-addr", nil); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("err = %v", err)
	}
	if err := dialControl(false)("tcp", "1.1.1.1:443", nil); err != nil {
		t.Fatalf("public addr: %v", err)
	}
	if err := dialControl(false)("tcp", net.JoinHostPort("::1", "80"), nil); !errors.Is(err, ErrBlockedAddress) {
		t.Fatalf("v6 loopback: %v", err)
	}
}
