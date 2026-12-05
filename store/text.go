package store

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

const replacement = "\uFFFD"

// CheckText reports ErrInvalidInput when s contains a NUL byte or is not
// valid UTF-8. field is included in the error for diagnostics.
func CheckText(field, s string) error {
	if strings.IndexByte(s, 0) >= 0 {
		return fmt.Errorf("%s contains a NUL byte: %w", field, ErrInvalidInput)
	}
	if !utf8.ValidString(s) {
		return fmt.Errorf("%s is not valid UTF-8: %w", field, ErrInvalidInput)
	}
	return nil
}

// SanitizeText replaces NUL bytes and invalid UTF-8 sequences with U+FFFD
// so a diagnostic can be stored. The result is valid UTF-8 and contains no
// NUL. Byte fields must not be passed through this.
func SanitizeText(s string) string {
	if s == "" {
		return s
	}
	if strings.IndexByte(s, 0) >= 0 {
		s = strings.ReplaceAll(s, "\x00", replacement)
	}
	if utf8.ValidString(s) {
		return s
	}
	return strings.ToValidUTF8(s, replacement)
}

// CheckEventTexts validates the identifying text fields of a new event.
func CheckEventTexts(e NewEvent) error {
	for _, c := range []struct{ field, value string }{
		{"source", e.Source},
		{"endpoint", e.Endpoint},
		{"content type", e.ContentType},
		{"dedupe key", e.DedupeKey},
	} {
		if err := CheckText(c.field, c.value); err != nil {
			return err
		}
	}
	return nil
}

// CheckJobTexts validates the identifying text fields of a new job.
func CheckJobTexts(j NewJob) error {
	if err := CheckText("queue", j.Queue); err != nil {
		return err
	}
	return CheckText("kind", j.Kind)
}
