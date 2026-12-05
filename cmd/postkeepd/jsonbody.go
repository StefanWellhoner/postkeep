package main

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
)

// decodeJSONBody reads exactly one JSON value into dst from r.Body.
// The request must be application/json (415 otherwise). The body is capped
// at maxBytes (413 when exceeded). Unknown fields and trailing values are
// rejected with 400. A non-zero status is the HTTP status and msg the error
// string; the body has not been written.
func decodeJSONBody(w http.ResponseWriter, r *http.Request, dst any, maxBytes int64) (status int, msg string) {
	mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mt != "application/json" {
		return http.StatusUnsupportedMediaType, "content type must be application/json"
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return http.StatusRequestEntityTooLarge, "request body too large"
		}
		return http.StatusBadRequest, "invalid request body"
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return http.StatusBadRequest, "invalid request body"
	}
	return 0, ""
}
