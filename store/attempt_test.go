package store_test

import (
	"bytes"
	"testing"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

func TestBoundAttemptOutput(t *testing.T) {
	maxOut := store.MaxAttemptOutputBytes
	if maxOut != 64<<10 {
		t.Fatalf("MaxAttemptOutputBytes = %d, want 64 KiB", maxOut)
	}
	binary := bytes.Repeat([]byte{0x00, 0xff, 0x0a, '{'}, maxOut/4+1) // longer than cap, includes NUL
	tests := []struct {
		name      string
		in        []byte
		already   bool
		wantLen   int
		wantTrunc bool
		wantOrig  int64
	}{
		{"nil", nil, false, 0, false, 0},
		{"empty", []byte{}, false, 0, false, 0},
		{"below cap", []byte("ok"), false, 2, false, 2},
		{"exact cap", bytes.Repeat([]byte("a"), maxOut), false, maxOut, false, int64(maxOut)},
		{"cap+1", bytes.Repeat([]byte("b"), maxOut+1), false, maxOut, true, int64(maxOut + 1)},
		{"binary over cap", binary, false, maxOut, true, int64(len(binary))},
		{"capture truncated below cap", bytes.Repeat([]byte("c"), 100), true, 100, true, 100},
		{"capture truncated above cap", bytes.Repeat([]byte("d"), maxOut+50), true, maxOut, true, int64(maxOut + 50)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, trunc, orig := store.BoundAttemptOutput(tt.in, tt.already)
			if len(out) != tt.wantLen || trunc != tt.wantTrunc || orig != tt.wantOrig {
				t.Fatalf("len=%d trunc=%v orig=%d, want len=%d trunc=%v orig=%d",
					len(out), trunc, orig, tt.wantLen, tt.wantTrunc, tt.wantOrig)
			}
			if tt.wantLen > 0 && !bytes.Equal(out, tt.in[:tt.wantLen]) {
				t.Fatal("truncated output is not a byte-prefix of the input")
			}
			if trunc && len(tt.in) > maxOut && len(out) == len(tt.in) {
				t.Fatal("over-cap input was not shortened")
			}
		})
	}
}
