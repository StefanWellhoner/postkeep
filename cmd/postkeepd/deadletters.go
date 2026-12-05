package main

import (
	"context"
	"errors"
	"net/http"
	"time"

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

type requeueSkipJSON struct {
	ID     int64                   `json:"id"`
	Reason store.RequeueSkipReason `json:"reason"`
}

type requeueResponseJSON struct {
	Requeued []jobListItemJSON `json:"requeued"`
	Skipped  []requeueSkipJSON `json:"skipped"`
}

type deadLetterListJSON struct {
	Jobs []deadLetterItemJSON `json:"jobs"`
}

type deadLetterItemJSON struct {
	jobListItemJSON
	FailureReason store.DeadLetterReason `json:"failure_reason"`
}

func encodeDeadLetterItem(d store.DeadLetter, now time.Time) deadLetterItemJSON {
	return deadLetterItemJSON{
		jobListItemJSON: encodeJobListItem(d.Job, now),
		FailureReason:   d.Reason,
	}
}

// serveDeadLetters lists the dead letter queue newest first: the same item
// shape and before/limit paging as GET /api/jobs, plus failure_reason, and
// filtered by queue and kind. The id set matches GET /api/jobs?state=failed
// with the same filters.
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
	var jobs []store.DeadLetter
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
	out := make([]deadLetterItemJSON, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, encodeDeadLetterItem(j, now))
	}
	writeJSON(w, http.StatusOK, deadLetterListJSON{Jobs: out})
}

// serveRequeueDeadLetters moves a selection of dead letter jobs back to
// pending. Body: {"ids":[...]} as application/json. Ids that are not dead
// letters or unknown are reported in skipped, so a retried request is
// harmless. A well-formed partial requeue always returns 200.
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
	var req requeueRequestJSON
	if status, msg := decodeJSONBody(w, r, &req, maxRequeueBody); status != 0 {
		writeJSONError(w, status, msg)
		return
	}
	if len(req.IDs) == 0 || len(req.IDs) > store.MaxRequeueDeadLetters {
		writeJSONError(w, http.StatusBadRequest, "invalid ids")
		return
	}
	res, err := dl.RequeueDeadLetters(r.Context(), req.IDs)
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
		Skipped:  make([]requeueSkipJSON, 0, len(res.Skipped)),
	}
	for _, j := range res.Requeued {
		out.Requeued = append(out.Requeued, encodeJobListItem(j, now))
	}
	for _, sk := range res.Skipped {
		out.Skipped = append(out.Skipped, requeueSkipJSON{ID: sk.ID, Reason: sk.Reason})
	}
	writeJSON(w, http.StatusOK, out)
}
