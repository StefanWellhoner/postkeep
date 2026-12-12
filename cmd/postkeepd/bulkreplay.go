package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// bulkReplayPattern has no method so a non-POST request reaches the handler
// and gets 405 instead of falling through to the UI catch-all, like the
// per-event replay route.
const bulkReplayPattern = "/api/events/replay"

const (
	// maxBulkReplayBody bounds the filter body; it holds a few short strings.
	maxBulkReplayBody = 8 << 10
	// bulkReplayTimeout bounds one run. The run is detached from the
	// client connection so a closed tab does not stop it halfway, and the
	// write deadline is pushed past this so the summary still arrives.
	bulkReplayTimeout = 5 * time.Minute
)

// bulkReplayer is the Client surface behind POST /api/events/replay.
type bulkReplayer interface {
	ReplayMatching(ctx context.Context, opts postkeep.ReplayMatchingOpts) (postkeep.ReplayMatchingResult, error)
}

// bulkReplayRequestJSON uses the GET /api/events filter names, so the UI
// can send the filters it is showing.
type bulkReplayRequestJSON struct {
	Source         string `json:"source"`
	Input          string `json:"input"`
	ReceivedAfter  string `json:"received_after"`
	ReceivedBefore string `json:"received_before"`
	HasFailedJobs  bool   `json:"has_failed_jobs"`
	DryRun         bool   `json:"dry_run"`
}

type bulkReplayResponseJSON struct {
	DryRun    bool  `json:"dry_run"`
	Matched   int64 `json:"matched"`
	Max       int   `json:"max"`
	OverLimit bool  `json:"over_limit"`
	Replayed  int   `json:"replayed"`
	Jobs      int   `json:"jobs"`
	Skipped   int   `json:"skipped"`
}

// bulkReplayFailureJSON is the 500 body when a run fails. It carries the
// counts of what committed before the failure, so the caller knows a retry
// could replay those events again.
type bulkReplayFailureJSON struct {
	Error    string `json:"error"`
	Replayed int    `json:"replayed"`
	Jobs     int    `json:"jobs"`
	Skipped  int    `json:"skipped"`
}

type bulkReplayLimitJSON struct {
	Error   string `json:"error"`
	Matched int64  `json:"matched"`
	Max     int    `json:"max"`
}

// bulkReplayHandler serves POST /api/events/replay (PK-52). The JSON body
// holds the event filters plus dry_run. A dry run returns how many events
// match and the cap, and changes nothing. A real run over the cap returns
// 422 with the count and the cap and enqueues nothing; otherwise every
// matching event is replayed through the current rules and the response
// sums up the run.
type bulkReplayHandler struct {
	replay bulkReplayer
	max    int // <= 0 means postkeep.DefaultMaxReplayEvents
	log    zerolog.Logger
	// running is shared by every copy of the handler and admits one real
	// run at a time; a second run gets 409.
	running *atomic.Bool
}

// newBulkReplayHandler builds the handler with its own run guard.
func newBulkReplayHandler(replay bulkReplayer, limit int, log zerolog.Logger) bulkReplayHandler {
	return bulkReplayHandler{replay: replay, max: limit, log: log, running: &atomic.Bool{}}
}

func (h bulkReplayHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	const op = "bulk replay failed"
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if h.replay == nil {
		logAPIError(h.log, r, errors.New("postkeepd: bulk replayer is nil"), op)
		writeJSONError(w, http.StatusInternalServerError, op)
		return
	}
	var req bulkReplayRequestJSON
	if status, msg := decodeJSONBody(w, r, &req, maxBulkReplayBody); status != 0 {
		writeJSONError(w, status, msg)
		return
	}
	filter, msg := req.filter()
	if msg != "" {
		writeJSONError(w, http.StatusBadRequest, msg)
		return
	}
	if !req.DryRun && h.running != nil {
		if !h.running.CompareAndSwap(false, true) {
			writeJSONError(w, http.StatusConflict, "a bulk replay is already running")
			return
		}
		defer h.running.Store(false)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), bulkReplayTimeout)
	defer cancel()
	if !req.DryRun {
		// Best effort: a recorder in tests has no deadline to move.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(bulkReplayTimeout + 10*time.Second))
	}
	res, err := h.replay.ReplayMatching(ctx, postkeep.ReplayMatchingOpts{Filter: filter, Max: h.max, DryRun: req.DryRun})
	var limit *postkeep.ReplayLimitError
	switch {
	case errors.As(err, &limit):
		writeJSON(w, http.StatusUnprocessableEntity, bulkReplayLimitJSON{
			Error:   fmt.Sprintf("replay matches %d events, more than the limit of %d; narrow the filters", limit.Matched, limit.Max),
			Matched: limit.Matched,
			Max:     limit.Max,
		})
		return
	case err != nil:
		h.log.Error().Err(err).Str("route", r.Method+" "+r.URL.Path).Int("status", http.StatusInternalServerError).
			Int("replayed", res.Events).Int("jobs", res.Jobs).Msg(op)
		msg := op
		if res.Events > 0 {
			msg = fmt.Sprintf("%s after replaying %d events", op, res.Events)
		}
		writeJSON(w, http.StatusInternalServerError, bulkReplayFailureJSON{
			Error: msg, Replayed: res.Events, Jobs: res.Jobs, Skipped: res.Skipped,
		})
		return
	}
	writeJSON(w, http.StatusOK, bulkReplayResponseJSON{
		DryRun:    res.DryRun,
		Matched:   res.Matched,
		Max:       res.Max,
		OverLimit: res.Matched > int64(res.Max),
		Replayed:  res.Events,
		Jobs:      res.Jobs,
		Skipped:   res.Skipped,
	})
}

// filter validates the body with the GET /api/events rules and messages.
func (req bulkReplayRequestJSON) filter() (postkeep.ReplayFilter, string) {
	q := url.Values{}
	for k, v := range map[string]string{
		"source": req.Source, "input": req.Input,
		"received_after": req.ReceivedAfter, "received_before": req.ReceivedBefore,
	} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if req.HasFailedJobs {
		q.Set("has_failed_jobs", "true")
	}
	var o store.ListEventsOpts
	if msg := parseEventListFilters(q, &o); msg != "" {
		return postkeep.ReplayFilter{}, msg
	}
	return postkeep.ReplayFilter{
		Source:         o.Source,
		Input:          o.Input,
		ReceivedAfter:  o.ReceivedAfter,
		ReceivedBefore: o.ReceivedBefore,
		HasFailedJobs:  o.HasFailedJobs,
	}, ""
}
