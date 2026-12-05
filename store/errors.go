package store

import "errors"

// Sentinel errors returned by store implementations. Drivers should wrap these
// with %w so callers can use errors.Is.
var (
	// ErrNotFound means the requested event, job, queue, or attempt does not exist.
	ErrNotFound = errors.New("store: not found")

	// ErrConflict means a uniqueness or state conflict (e.g. claim race already taken).
	ErrConflict = errors.New("store: conflict")

	// ErrQueuePaused means the queue refuses new claims because it is paused.
	ErrQueuePaused = errors.New("store: queue paused")

	// ErrBodyTooLarge means an event body exceeds the configured size cap.
	ErrBodyTooLarge = errors.New("store: body too large")

	// ErrHeadersTooLarge means an event's encoded headers exceed the
	// configured size cap.
	ErrHeadersTooLarge = errors.New("store: headers too large")

	// ErrInvalidInput means a text field contained a NUL byte or was not
	// valid UTF-8. Identifying fields (source, endpoint, queue, kind,
	// dedupe key, content type) are rejected; free-text diagnostics are
	// sanitised instead. See CheckText and SanitizeText.
	ErrInvalidInput = errors.New("store: invalid input")
)
