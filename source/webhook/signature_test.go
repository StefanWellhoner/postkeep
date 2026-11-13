package webhook

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"testing"
	"time"
)

func headerMAC(secret, tRaw string, body []byte) string {
	m := hmac.New(sha256.New, []byte(secret))
	m.Write([]byte(tRaw))
	m.Write([]byte("."))
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

func TestParseSignature(t *testing.T) {
	mac := headerMAC("s", "1700000000", []byte("body"))
	mac2 := headerMAC("other", "1700000000", []byte("body"))
	tests := []struct {
		name    string
		header  string
		wantOK  bool
		wantT   int64
		wantRaw string
		wantN   int
	}{
		{name: "valid", header: "t=1700000000,v1=" + mac, wantOK: true, wantT: 1700000000, wantRaw: "1700000000", wantN: 1},
		{name: "spaces", header: " t = 1700000000 , v1 = " + mac + " ", wantOK: true, wantT: 1700000000, wantRaw: "1700000000", wantN: 1},
		{name: "unknown key ignored", header: "t=1700000000,v1=" + mac + ",v0=deadbeef", wantOK: true, wantT: 1700000000, wantRaw: "1700000000", wantN: 1},
		{name: "multiple v1", header: "t=1700000000,v1=" + mac + ",v1=" + mac2, wantOK: true, wantT: 1700000000, wantRaw: "1700000000", wantN: 2},
		{name: "v1 first", header: "v1=" + mac + ",t=1700000000", wantOK: true, wantT: 1700000000, wantRaw: "1700000000", wantN: 1},
		{name: "uppercase hex", header: "t=1700000000,v1=" + "AABB", wantOK: true, wantT: 1700000000, wantRaw: "1700000000", wantN: 1},
		{name: "invalid v1 skipped if another is good", header: "t=1700000000,v1=zz,v1=" + mac, wantOK: true, wantT: 1700000000, wantRaw: "1700000000", wantN: 1},
		{name: "empty", header: "", wantOK: false},
		{name: "missing t", header: "v1=" + mac, wantOK: false},
		{name: "missing v1", header: "t=1700000000", wantOK: false},
		{name: "empty t", header: "t=,v1=" + mac, wantOK: false},
		{name: "non-integer t", header: "t=1700000000.5,v1=" + mac, wantOK: false},
		{name: "two t values", header: "t=1,t=2,v1=" + mac, wantOK: false},
		{name: "legacy body-only hex", header: mac, wantOK: false},
		{name: "not hex v1 only", header: "t=1700000000,v1=zz", wantOK: false},
		{name: "odd hex v1 only", header: "t=1700000000,v1=abc", wantOK: false},
		{name: "empty v1 only", header: "t=1700000000,v1=", wantOK: false},
		{name: "bare token", header: "t=1700000000,v1=" + mac + ",nope", wantOK: false},
		{name: "only unknown keys", header: "v0=ab", wantOK: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p, ok := parseSignature(tt.header)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v (%+v)", ok, tt.wantOK, p)
			}
			if !tt.wantOK {
				return
			}
			if p.t != tt.wantT || p.tRaw != tt.wantRaw || len(p.v1) != tt.wantN {
				t.Fatalf("parsed = {t:%d raw:%q n:%d}, want {t:%d raw:%q n:%d}", p.t, p.tRaw, len(p.v1), tt.wantT, tt.wantRaw, tt.wantN)
			}
		})
	}
}

func TestWithinTolerance(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	tol := 5 * time.Minute
	tests := []struct {
		name string
		t    int64
		want bool
	}{
		{name: "now", t: now.Unix(), want: true},
		{name: "boundary past", t: now.Add(-tol).Unix(), want: true},
		{name: "boundary future", t: now.Add(tol).Unix(), want: true},
		{name: "just over past", t: now.Add(-tol - time.Second).Unix(), want: false},
		{name: "just over future", t: now.Add(tol + time.Second).Unix(), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := withinTolerance(now, tt.t, tol); got != tt.want {
				t.Fatalf("withinTolerance(%d) = %v, want %v", tt.t, got, tt.want)
			}
		})
	}
}

func TestValidSignature(t *testing.T) {
	const secret = "s3cret"
	body := []byte(`{"a":1}`)
	tRaw := "1700000000"
	good := mustDecode(t, headerMAC(secret, tRaw, body))
	other := mustDecode(t, headerMAC("wrong", tRaw, body))
	tampered := mustDecode(t, headerMAC(secret, tRaw, []byte(`{"a":2}`)))
	p := parsedSignature{t: 1700000000, tRaw: tRaw, v1: [][]byte{good}}
	if !validSignature(secret, body, p) {
		t.Fatal("expected valid signature")
	}
	if validSignature("wrong", body, p) {
		t.Fatal("wrong secret accepted")
	}
	if validSignature(secret, []byte(`{"a":2}`), p) {
		t.Fatal("tampered body accepted")
	}
	if validSignature(secret, body, parsedSignature{tRaw: "1699999999", v1: [][]byte{good}}) {
		t.Fatal("tampered timestamp accepted")
	}
	if !validSignature(secret, body, parsedSignature{tRaw: tRaw, v1: [][]byte{other, good}}) {
		t.Fatal("multiple v1 with one match rejected")
	}
	if validSignature(secret, body, parsedSignature{tRaw: tRaw, v1: [][]byte{other, tampered}}) {
		t.Fatal("multiple wrong v1 accepted")
	}
}

func mustDecode(t *testing.T, s string) []byte {
	t.Helper()
	b, err := hex.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func FuzzParseSignature(f *testing.F) {
	mac := headerMAC("s", "1700000000", []byte("body"))
	for _, seed := range []string{
		"",
		"t=1,v1=ab",
		"t=1700000000,v1=" + mac,
		"v1=" + mac + ",t=1700000000",
		"t=1700000000,v1=" + mac + ",v1=ff",
		"t=1,t=2,v1=aa",
		"t=1,v1=zz",
		"t=,v1=aa",
		"v1=aa",
		mac,
		"t=1700000000,v1=" + mac + ",v0=x",
		"t = 1 , v1 = aa",
		"nope",
		"t=1,v1=abc",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, header string) {
		p, ok := parseSignature(header)
		if !ok {
			return
		}
		if p.tRaw == "" || len(p.v1) == 0 {
			t.Fatalf("ok but missing fields: %+v", p)
		}
		n, err := strconv.ParseInt(p.tRaw, 10, 64)
		if err != nil || n != p.t {
			t.Fatalf("tRaw %q vs t %d: %v", p.tRaw, p.t, err)
		}
		for i, sig := range p.v1 {
			if len(sig) == 0 {
				t.Fatalf("empty v1 at %d", i)
			}
		}
		// A second parse of the same header must agree.
		p2, ok2 := parseSignature(header)
		if !ok2 || p2.t != p.t || p2.tRaw != p.tRaw || len(p2.v1) != len(p.v1) {
			t.Fatalf("reparse mismatch: %+v vs %+v", p, p2)
		}
	})
}
