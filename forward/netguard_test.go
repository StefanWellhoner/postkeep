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

		// PK-81: discard prefix is blocked outright.
		{"100::", true},
		{"100::1", true},
		{"100:0:0:1::1", false}, // outside 100::/64

		// PK-81: NAT64 64:ff9b::/96 embeds the IPv4 in the last 32 bits.
		{"64:ff9b::a00:1", true},      // 10.0.0.1
		{"64:ff9b::7f00:1", true},     // 127.0.0.1
		{"64:ff9b::a9fe:a9fe", true},  // 169.254.169.254
		{"64:ff9b::c0a8:101", true},   // 192.168.1.1
		{"64:ff9b::808:808", false},   // 8.8.8.8
		{"64:ff9b::5db8:d822", false}, // 93.184.216.34
		{"64:ff9b:0:1::a00:1", false}, // outside /96, not blocked as a whole

		// PK-81: 6to4 2002::/16 embeds the IPv4 in bits 16-47.
		{"2002:a00:1::1", true},        // 10.0.0.1
		{"2002:7f00:1::", true},        // 127.0.0.1
		{"2002:a9fe:a9fe::1", true},    // 169.254.169.254
		{"2002:c0a8:101:1::1", true},   // 192.168.1.1
		{"2002:808:808::1", false},     // 8.8.8.8
		{"2002:5db8:d822:1::1", false}, // 93.184.216.34

		// PK-81: Teredo 2001::/32 has the server IPv4 in bytes 4-7 and the
		// client IPv4 bit-inverted in bytes 12-15.
		{"2001:0:808:808::f5ff:fffe", true},   // public server, client 10.0.0.1
		{"2001:0:808:808::80ff:fffe", true},   // public server, client 127.0.0.1
		{"2001:0:a00:101::f7f7:f7f7", true},   // server 10.0.1.1, public client
		{"2001:0:4136:e378::3fff:fdd2", true}, // RFC 4380 example, client 192.0.2.45
		{"2001:0:808:808::f7f7:fbfb", false},  // public server 8.8.8.8, client 8.8.4.4
		{"2001:4860:4860::8888", false},       // other 2001::/16 space is untouched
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
