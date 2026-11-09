package store

// MaxAttemptOutputBytes is the maximum number of raw output bytes persisted
// on a job attempt (64 KiB). Drivers must enforce this cap at the persistence
// boundary for both successful and failed attempts, even when a worker
// captured more (for example a forwarding Target with a higher
// MaxResponseBytes).
const MaxAttemptOutputBytes = 64 << 10

// BoundAttemptOutput applies MaxAttemptOutputBytes to in. It returns the
// (possibly shortened) slice, a flag that is true if alreadyTruncated or
// this cap removed bytes, and the pre-cap size of in. Truncation is
// byte-safe: it never slices strings or clips JSON tokens.
func BoundAttemptOutput(in []byte, alreadyTruncated bool) (out []byte, truncated bool, original int64) {
	original = int64(len(in))
	truncated = alreadyTruncated
	if len(in) > MaxAttemptOutputBytes {
		out = append([]byte(nil), in[:MaxAttemptOutputBytes]...)
		truncated = true
		return out, truncated, original
	}
	return in, truncated, original
}
