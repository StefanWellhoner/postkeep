package store

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestCheckText(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		wantErr bool
	}{
		{"empty", "", false},
		{"ascii", "webhook", false},
		{"unicode", "end-пойнт", false},
		{"nul", "a\x00b", true},
		{"leading nul", "\x00x", true},
		{"trailing nul", "x\x00", true},
		{"only nul", "\x00", true},
		{"invalid utf8", "a\xffb", true},
		{"truncated utf8", "\xc3", true},
		{"overlong", "\xc0\x80", true},
		{"nul and invalid", "\x00\xff", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := CheckText("source", tt.in)
			if tt.wantErr {
				if !errors.Is(err, ErrInvalidInput) {
					t.Fatalf("CheckText(%q) = %v, want ErrInvalidInput", tt.in, err)
				}
				if !strings.Contains(err.Error(), "source") {
					t.Fatalf("error %q should name the field", err)
				}
				return
			}
			if err != nil {
				t.Fatalf("CheckText(%q) = %v, want nil", tt.in, err)
			}
		})
	}
}

func TestSanitizeText(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{"empty", "", ""},
		{"clean", "boom", "boom"},
		{"nul", "a\x00b", "a\uFFFDb"},
		{"invalid", "a\xffb", "a\uFFFDb"},
		{"nul and invalid", "\x00\xff", "\uFFFD\uFFFD"},
		{"already replacement", "ok\uFFFD", "ok\uFFFD"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := SanitizeText(tt.in)
			if got != tt.want {
				t.Fatalf("SanitizeText(%q) = %q, want %q", tt.in, got, tt.want)
			}
			if !utf8.ValidString(got) || strings.IndexByte(got, 0) >= 0 {
				t.Fatalf("SanitizeText(%q) = %q is not clean UTF-8", tt.in, got)
			}
		})
	}
}

func TestCheckEventAndJobTexts(t *testing.T) {
	bad := "x\x00y"
	if err := CheckEventTexts(NewEvent{Source: bad}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("source: %v", err)
	}
	if err := CheckEventTexts(NewEvent{Endpoint: "e\xff"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("endpoint: %v", err)
	}
	if err := CheckJobTexts(NewJob{Queue: "q\x00", Kind: "k"}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("queue: %v", err)
	}
	if err := CheckEventTexts(NewEvent{Source: "webhook", Endpoint: "orders"}); err != nil {
		t.Fatal(err)
	}
}

func FuzzCheckText(f *testing.F) {
	for _, s := range []string{"", "ok", "a\x00b", "a\xffb", "end-пойнт", "\xc3\x28"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		err := CheckText("field", s)
		valid := utf8.ValidString(s) && strings.IndexByte(s, 0) < 0
		if valid {
			if err != nil {
				t.Fatalf("CheckText(%q) = %v, want nil", s, err)
			}
		} else if !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("CheckText(%q) = %v, want ErrInvalidInput", s, err)
		}
		out := SanitizeText(s)
		if !utf8.ValidString(out) || strings.IndexByte(out, 0) >= 0 {
			t.Fatalf("SanitizeText(%q) = %q is not clean", s, out)
		}
	})
}
