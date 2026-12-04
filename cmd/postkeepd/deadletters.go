package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

const (
	deadLettersPattern = "GET /api/dead-letters"
	// requeuePattern has no method so a non-POST request gets 405 instead of
	// falling through to the UI catch-all, like the job retry route.
	requeuePattern = "/api/dead-letters/requeue"

	// maxRequeueBody bounds the requeue request body: MaxRequeueDeadLetters
	// ids of up to 19 digits plus separators fit comfortably.
	maxRequeueBody = 64 << 10
)

// deadLetterActions is the Client surface behind the requeue route. Going
// through the Client wakes its claim loop and logs the audit line.
type deadLetterActions interface {
	RequeueDeadLetters(ctx context.Context, ids []int64) (store.RequeueResult, error)
}

type requeueRequestJSON struct {
	IDs []int64 `json:"ids"`
}

type requeueResponseJSON struct {
	Requeued []jobListItemJSON `json:"requeued"`
	NotDead  []int64           `json:"not_dead"`
	NotFound []int64           `json:"not_found"`
}

// serveDeadLetters lists the dead letter queue newest first: the same item
// shape and before/limit paging as GET /api/jobs, filtered by queue and kind.
func (h apiHandler) serveDeadLetters(w http.ResponseWriter, r *http.Request) {
	const op = "list dead letters failed"
	if h.store == nil {
		logAPIError(h.log, r, errAPIStoreNil, op)
		writeJSONError(w, http.StatusInternalServerError, op)
		return
	}
	q := r.URL.Query()
	limit, err := parseLimit(q.Get("limit"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid limit")
		return
	}
	opts := store.DeadLetterOpts{Queue: q.Get("queue"), Kind: q.Get("kind"), Limit: limit}
	var beforeID int64
	if raw := q.Get("before"); raw != "" {
		if beforeID, err = parseCursorID(raw); err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid before")
			return
		}
	}
	var jobs []store.Job
	err = h.withReadTx(r.Context(), func(s apiStore) error {
		if beforeID != 0 {
			j, err := s.GetJob(r.Context(), beforeID)
			if err != nil {
				return err
			}
			opts.Before = &store.JobCursor{CreatedAt: j.CreatedAt, ID: j.ID}
		}
		var err error
		jobs, err = store.ListDeadLetters(r.Context(), s, opts)
		return err
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusBadRequest, "invalid before")
			return
		}
		logAPIError(h.log, r, err, op)
		writeJSONError(w, http.StatusInternalServerError, op)
		return
	}
	now := h.clock()
	out := make([]jobListItemJSON, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, encodeJobListItem(j, now))
	}
	writeJSON(w, http.StatusOK, jobsListJSON{Jobs: out})
}

// serveRequeueDeadLetters moves a selection of dead letter jobs back to
// pending. Body: {"ids":[...]} as application/json. Ids that are not dead
// letters or unknown are reported, so a retried request is harmless.
func (h apiHandler) serveRequeueDeadLetters(w http.ResponseWriter, r *http.Request) {
	const op = "requeue dead letters failed"
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	dl, ok := h.jobs.(deadLetterActions)
	if !ok {
		logAPIError(h.log, r, errAPIJobsNil, op)
		writeJSONError(w, http.StatusInternalServerError, op)
		return
	}
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		writeJSONError(w, http.StatusUnsupportedMediaType, "content type must be application/json")
		return
	}
	ids, status, msg := decodeRequeueIDs(w, r)
	if status != 0 {
		writeJSONError(w, status, msg)
		return
	}
	res, err := dl.RequeueDeadLetters(r.Context(), ids)
	if err != nil {
		if errors.Is(err, store.ErrInvalidRequeue) {
			writeJSONError(w, http.StatusBadRequest, "invalid ids")
			return
		}
		logAPIError(h.log, r, err, op)
		writeJSONError(w, http.StatusInternalServerError, op)
		return
	}
	now := h.clock()
	out := requeueResponseJSON{
		Requeued: make([]jobListItemJSON, 0, len(res.Requeued)),
		NotDead:  nonNil(res.NotDead),
		NotFound: nonNil(res.NotFound),
	}
	for _, j := range res.Requeued {
		out.Requeued = append(out.Requeued, encodeJobListItem(j, now))
	}
	writeJSON(w, http.StatusOK, out)
}

// decodeRequeueIDs reads exactly one bounded JSON object with an ids list.
// A non-zero status means the request is rejected with msg.
func decodeRequeueIDs(w http.ResponseWriter, r *http.Request) ([]int64, int, string) {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequeueBody))
	dec.DisallowUnknownFields()
	var req requeueRequestJSON
	if err := dec.Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return nil, http.StatusRequestEntityTooLarge, "request body too large"
		}
		return nil, http.StatusBadRequest, "invalid request body"
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, http.StatusBadRequest, "invalid request body"
	}
	if len(req.IDs) == 0 || len(req.IDs) > store.MaxRequeueDeadLetters {
		return nil, http.StatusBadRequest, "invalid ids"
	}
	return req.IDs, 0, ""
}

func nonNil(ids []int64) []int64 {
	if ids == nil {
		return []int64{}
	}
	return ids
}
