package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDecodeJSONBody(t *testing.T) {
	type body struct {
		IDs []int64 `json:"ids"`
	}
	const capBytes int64 = 64
	tests := []struct {
		name        string
		contentType string
		raw         string
		wantStatus  int
		wantMsg     string
		wantIDs     []int64
	}{
		{"ok", "application/json", `{"ids":[1,2]}`, 0, "", []int64{1, 2}},
		{"charset", "application/json; charset=utf-8", `{"ids":[3]}`, 0, "", []int64{3}},
		{"missing content type", "", `{"ids":[1]}`, http.StatusUnsupportedMediaType, "content type must be application/json", nil},
		{"wrong content type", "text/plain", `{"ids":[1]}`, http.StatusUnsupportedMediaType, "content type must be application/json", nil},
		{"malformed", "application/json", `{"ids":`, http.StatusBadRequest, "invalid request body", nil},
		{"empty body", "application/json", "", http.StatusBadRequest, "invalid request body", nil},
		{"unknown field", "application/json", `{"ids":[1],"all":true}`, http.StatusBadRequest, "invalid request body", nil},
		{"trailing value", "application/json", `{"ids":[1]} {}`, http.StatusBadRequest, "invalid request body", nil},
		{"too large", "application/json", `{"ids":[1],"pad":"` + strings.Repeat("x", int(capBytes)) + `"}`, http.StatusRequestEntityTooLarge, "request body too large", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(tt.raw))
			if tt.contentType != "" {
				req.Header.Set("Content-Type", tt.contentType)
			}
			rr := httptest.NewRecorder()
			var got body
			status, msg := decodeJSONBody(rr, req, &got, capBytes)
			if status != tt.wantStatus || msg != tt.wantMsg {
				t.Fatalf("status, msg = %d %q, want %d %q", status, msg, tt.wantStatus, tt.wantMsg)
			}
			if tt.wantStatus == 0 {
				if len(got.IDs) != len(tt.wantIDs) {
					t.Fatalf("ids = %v, want %v", got.IDs, tt.wantIDs)
				}
				for i := range tt.wantIDs {
					if got.IDs[i] != tt.wantIDs[i] {
						t.Fatalf("ids = %v, want %v", got.IDs, tt.wantIDs)
					}
				}
			}
		})
	}
}
