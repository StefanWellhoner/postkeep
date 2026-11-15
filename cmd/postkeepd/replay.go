package main

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// replayPattern has no method so a non-POST request reaches the handler
// and gets 405 instead of falling through to the UI catch-all (which 404s
// reserved /api paths).
const replayPattern = "/api/events/{id}/replay"

// eventReplayer is the narrow Client surface the replay handler needs.
type eventReplayer interface {
	Replay(ctx context.Context, eventID int64) ([]store.Job, error)
}

// replayHandler serves POST /api/events/{id}/replay. It runs the event
// through the current routing rules via Client.Replay and returns the
// jobs it created as {"jobs":[...]} (an empty list when no rule matches).
// The original jobs and attempts are untouched.
//
// Auth and the X-Postkeep-Request CSRF check come from the shared
// wrappers, as for job retry and cancel. A non-POST request returns 405,
// an invalid id 400 {"error":"invalid event id"}, and an unknown or
// purged event 404 {"error":"event not found"}.
type replayHandler struct {
	replay eventReplayer
	log    zerolog.Logger
	now    func() time.Time
}

func (h replayHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	id, err := parseEventID(r.PathValue("id"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid event id")
		return
	}
	if h.replay == nil {
		logAPIError(h.log, r, errors.New("postkeepd: replayer is nil"), "replay event failed")
		writeJSONError(w, http.StatusInternalServerError, "replay event failed")
		return
	}
	jobs, err := h.replay.Replay(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "event not found")
			return
		}
		logAPIError(h.log, r, err, "replay event failed")
		writeJSONError(w, http.StatusInternalServerError, "replay event failed")
		return
	}
	now := time.Now()
	if h.now != nil {
		now = h.now()
	}
	out := make([]jobListItemJSON, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, encodeJobListItem(j, now))
	}
	writeJSON(w, http.StatusOK, jobsListJSON{Jobs: out})
}
