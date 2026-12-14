package main

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/source/webhook"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// Default and maximum page sizes for the list APIs (same spirit as the store).
const (
	defaultAPILimit = 50
	maxAPILimit     = 1000
)

const (
	eventsPattern = "GET /api/events"
	jobsPattern   = "GET /api/jobs"
	queuesPattern = "GET /api/queues"
	countsPattern = "GET /api/counts"
	pausePattern  = "POST /api/queues/{name}/pause"
	resumePattern = "POST /api/queues/{name}/resume"
	// retryPattern and cancelPattern have no method so a non-POST request
	// reaches the handler and gets 405 instead of falling through to the
	// UI catch-all (which 404s reserved /api paths), same as PK-38 replay.
	retryPattern  = "/api/jobs/{id}/retry"
	cancelPattern = "/api/jobs/{id}/cancel"
)

// apiStore is the narrow store surface the list and pause APIs need.
type apiStore interface {
	ListEvents(ctx context.Context, opts store.ListEventsOpts) ([]store.Event, error)
	GetEvent(ctx context.Context, id int64) (store.Event, error)
	CountEvents(ctx context.Context, since time.Time) (int64, error)
	CountEventsMatching(ctx context.Context, opts store.ListEventsOpts) (int64, error)
	ListEventEndpoints(ctx context.Context) ([]string, error)
	ListJobs(ctx context.Context, opts store.ListJobsOpts) ([]store.Job, error)
	GetJob(ctx context.Context, id int64) (store.Job, error)
	CountJobs(ctx context.Context, now time.Time) (store.JobCounts, error)
	JobCountsByEvent(ctx context.Context, eventIDs []int64) ([]store.EventJobCounts, error)
	ListQueueStats(ctx context.Context, opts store.ListQueuesOpts) ([]store.QueueStats, error)
	CountQueues(ctx context.Context) (store.QueueCounts, error)
	PauseQueue(ctx context.Context, name string) (store.Queue, error)
	ResumeQueue(ctx context.Context, name string) (store.Queue, error)
}

// jobActions is the narrow Client surface behind the job retry and cancel
// routes. *postkeep.Client implements it: going through the Client (not the
// store) wakes the claim loop, so a cancelled running job frees its worker
// slot promptly, and logs the "job retried" / "job cancelled" audit line.
type jobActions interface {
	Retry(ctx context.Context, id int64) (store.Job, error)
	Cancel(ctx context.Context, id int64) (store.Job, error)
}

// apiExtras are sidebar counts that come from postkeepd config, not the store.
type apiExtras struct {
	WebhookEndpoints int
	RoutingRules     int
	HTTPTargets      int
}

// apiHandler serves the JSON list, counts and queue pause/resume APIs.
type apiHandler struct {
	store  apiStore
	jobs   jobActions
	log    zerolog.Logger
	now    func() time.Time
	extras apiExtras
}

func (h apiHandler) clock() time.Time {
	if h.now != nil {
		return h.now()
	}
	return time.Now()
}

// withReadTx runs fn against a consistent snapshot when the store offers
// WithReadTx (the SQLite driver does). Otherwise fn runs on h.store directly.
func (h apiHandler) withReadTx(ctx context.Context, fn func(apiStore) error) error {
	if tx, ok := h.store.(interface {
		WithReadTx(context.Context, func(store.Store) error) error
	}); ok {
		return tx.WithReadTx(ctx, func(s store.Store) error { return fn(s) })
	}
	return fn(h.store)
}

func (h apiHandler) register(mux *http.ServeMux) {
	mux.Handle(eventsPattern, withETag(http.HandlerFunc(h.serveEvents)))
	mux.Handle(jobsPattern, withETag(http.HandlerFunc(h.serveJobs)))
	mux.Handle(queuesPattern, withETag(http.HandlerFunc(h.serveQueues)))
	mux.Handle(countsPattern, withETag(http.HandlerFunc(h.serveCounts)))
	mux.HandleFunc(pausePattern, h.servePause)
	mux.HandleFunc(resumePattern, h.serveResume)
	mux.HandleFunc(retryPattern, h.serveRetryJob)
	mux.HandleFunc(cancelPattern, h.serveCancelJob)
	mux.Handle(deadLettersPattern, withETag(http.HandlerFunc(h.serveDeadLetters)))
	mux.HandleFunc(requeuePattern, h.serveRequeueDeadLetters)
}

// logAPIError records a 500 with the error, route and status only — never
// request or response headers or bodies.
func logAPIError(log zerolog.Logger, r *http.Request, err error, msg string) {
	log.Error().Err(err).Str("route", r.Method+" "+r.URL.Path).Int("status", http.StatusInternalServerError).Msg(msg)
}

func (h apiHandler) serveEvents(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		logAPIError(h.log, r, errAPIStoreNil, "list events failed")
		writeJSONError(w, http.StatusInternalServerError, "list events failed")
		return
	}
	limit, err := parseLimit(r.URL.Query().Get("limit"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid limit")
		return
	}
	opts := store.ListEventsOpts{Limit: limit}
	if msg := parseEventListFilters(r.URL.Query(), &opts); msg != "" {
		writeJSONError(w, http.StatusBadRequest, msg)
		return
	}
	var beforeID int64
	if raw := r.URL.Query().Get("before"); raw != "" {
		beforeID, err = parseCursorID(raw)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid before")
			return
		}
	}
	var (
		events  []store.Event
		tallies []store.EventJobCounts
		total   int64
		inputs  []string
	)
	err = h.withReadTx(r.Context(), func(s apiStore) error {
		if beforeID != 0 {
			ev, err := s.GetEvent(r.Context(), beforeID)
			if err != nil {
				return err
			}
			opts.Before = &store.EventCursor{CreatedAt: ev.CreatedAt, ID: ev.ID}
		}
		var err error
		events, err = s.ListEvents(r.Context(), opts)
		if err != nil {
			return err
		}
		total, err = s.CountEventsMatching(r.Context(), opts)
		if err != nil {
			return err
		}
		inputs, err = s.ListEventEndpoints(r.Context())
		if err != nil {
			return err
		}
		ids := make([]int64, 0, len(events))
		for _, ev := range events {
			ids = append(ids, ev.ID)
		}
		tallies, err = s.JobCountsByEvent(r.Context(), ids)
		return err
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusBadRequest, "invalid before")
			return
		}
		logAPIError(h.log, r, err, "list events failed")
		writeJSONError(w, http.StatusInternalServerError, "list events failed")
		return
	}
	byID := make(map[int64]store.EventJobCounts, len(tallies))
	for _, c := range tallies {
		byID[c.EventID] = c
	}
	out := make([]eventListItemJSON, 0, len(events))
	for _, ev := range events {
		c := byID[ev.ID]
		out = append(out, encodeEventListItem(ev, c))
	}
	if inputs == nil {
		inputs = []string{}
	}
	writeJSON(w, http.StatusOK, eventsListJSON{Events: out, Total: total, Inputs: inputs})
}

func (h apiHandler) serveJobs(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		logAPIError(h.log, r, errAPIStoreNil, "list jobs failed")
		writeJSONError(w, http.StatusInternalServerError, "list jobs failed")
		return
	}
	limit, err := parseLimit(r.URL.Query().Get("limit"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid limit")
		return
	}
	q := r.URL.Query()
	opts := store.ListJobsOpts{Limit: limit, Queue: q.Get("queue"), Kind: q.Get("kind"), Now: h.clock()}
	if err := store.CheckText("queue", opts.Queue); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid queue")
		return
	}
	if err := store.CheckText("kind", opts.Kind); err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid kind")
		return
	}
	if raw := q.Get("state"); raw != "" {
		st := store.JobState(raw)
		if !validStoredJobState(st) {
			writeJSONError(w, http.StatusBadRequest, "invalid state")
			return
		}
		opts.State = st
	}
	if raw := q.Get("display_state"); raw != "" {
		ds := store.DisplayState(raw)
		if !store.ValidDisplayState(ds) {
			writeJSONError(w, http.StatusBadRequest, "invalid display_state")
			return
		}
		opts.DisplayState = ds
	}
	var beforeID int64
	if raw := q.Get("before"); raw != "" {
		beforeID, err = parseCursorID(raw)
		if err != nil {
			writeJSONError(w, http.StatusBadRequest, "invalid before")
			return
		}
	}
	var jobs []store.Job
	err = h.withReadTx(r.Context(), func(s apiStore) error {
		if beforeID != 0 {
			job, err := s.GetJob(r.Context(), beforeID)
			if err != nil {
				return err
			}
			opts.Before = &store.JobCursor{CreatedAt: job.CreatedAt, ID: job.ID}
		}
		var err error
		jobs, err = s.ListJobs(r.Context(), opts)
		return err
	})
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusBadRequest, "invalid before")
			return
		}
		logAPIError(h.log, r, err, "list jobs failed")
		writeJSONError(w, http.StatusInternalServerError, "list jobs failed")
		return
	}
	now := opts.Now
	out := make([]jobListItemJSON, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, encodeJobListItem(j, now))
	}
	writeJSON(w, http.StatusOK, jobsListJSON{Jobs: out})
}

func (h apiHandler) serveQueues(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		logAPIError(h.log, r, errAPIStoreNil, "list queues failed")
		writeJSONError(w, http.StatusInternalServerError, "list queues failed")
		return
	}
	limit, err := parseLimit(r.URL.Query().Get("limit"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid limit")
		return
	}
	opts := store.ListQueuesOpts{Limit: limit}
	if raw := r.URL.Query().Get("after"); raw != "" {
		opts.After = &store.QueueCursor{Name: raw}
	}
	qs, err := h.store.ListQueueStats(r.Context(), opts)
	if err != nil {
		logAPIError(h.log, r, err, "list queues failed")
		writeJSONError(w, http.StatusInternalServerError, "list queues failed")
		return
	}
	out := make([]queueListItemJSON, 0, len(qs))
	for _, q := range qs {
		out = append(out, encodeQueueListItem(q))
	}
	writeJSON(w, http.StatusOK, queuesListJSON{Queues: out})
}

func (h apiHandler) serveCounts(w http.ResponseWriter, r *http.Request) {
	if h.store == nil {
		logAPIError(h.log, r, errAPIStoreNil, "counts failed")
		writeJSONError(w, http.StatusInternalServerError, "counts failed")
		return
	}
	now := h.clock()
	var (
		events    int64
		events24h int64
		jobs      store.JobCounts
		queues    store.QueueCounts
	)
	err := h.withReadTx(r.Context(), func(s apiStore) error {
		var err error
		events, err = s.CountEvents(r.Context(), time.Time{})
		if err != nil {
			return err
		}
		events24h, err = s.CountEvents(r.Context(), now.Add(-24*time.Hour))
		if err != nil {
			return err
		}
		jobs, err = s.CountJobs(r.Context(), now)
		if err != nil {
			return err
		}
		queues, err = s.CountQueues(r.Context())
		return err
	})
	if err != nil {
		logAPIError(h.log, r, err, "counts failed")
		writeJSONError(w, http.StatusInternalServerError, "counts failed")
		return
	}
	writeJSON(w, http.StatusOK, countsJSON{
		Events:           events,
		Events24h:        events24h,
		Jobs:             encodeJobCounts(jobs),
		Queues:           queues.Total,
		QueuesPaused:     queues.Paused,
		WebhookEndpoints: h.extras.WebhookEndpoints,
		RoutingRules:     h.extras.RoutingRules,
		HTTPTargets:      h.extras.HTTPTargets,
	})
}

func (h apiHandler) servePause(w http.ResponseWriter, r *http.Request) {
	h.setPaused(w, r, true)
}

func (h apiHandler) serveResume(w http.ResponseWriter, r *http.Request) {
	h.setPaused(w, r, false)
}

func (h apiHandler) setPaused(w http.ResponseWriter, r *http.Request, paused bool) {
	op := "resume queue failed"
	if paused {
		op = "pause queue failed"
	}
	if h.store == nil {
		logAPIError(h.log, r, errAPIStoreNil, op)
		writeJSONError(w, http.StatusInternalServerError, op)
		return
	}
	name := r.PathValue("name")
	if name == "" {
		writeJSONError(w, http.StatusBadRequest, "invalid queue name")
		return
	}
	var (
		q   store.Queue
		err error
	)
	if paused {
		q, err = h.store.PauseQueue(r.Context(), name)
	} else {
		q, err = h.store.ResumeQueue(r.Context(), name)
	}
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "queue not found")
			return
		}
		logAPIError(h.log, r, err, op)
		writeJSONError(w, http.StatusInternalServerError, op)
		return
	}
	writeJSON(w, http.StatusOK, encodeQueueJSON(q))
}

func (h apiHandler) serveRetryJob(w http.ResponseWriter, r *http.Request) {
	h.mutateJob(w, r, "retry job failed", "job cannot be retried", func(ctx context.Context, id int64) (store.Job, error) {
		return h.jobs.Retry(ctx, id)
	})
}

func (h apiHandler) serveCancelJob(w http.ResponseWriter, r *http.Request) {
	h.mutateJob(w, r, "cancel job failed", "job cannot be cancelled", func(ctx context.Context, id int64) (store.Job, error) {
		return h.jobs.Cancel(ctx, id)
	})
}

func (h apiHandler) mutateJob(w http.ResponseWriter, r *http.Request, failOp, conflictMsg string, fn func(context.Context, int64) (store.Job, error)) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if h.jobs == nil {
		logAPIError(h.log, r, errAPIJobsNil, failOp)
		writeJSONError(w, http.StatusInternalServerError, failOp)
		return
	}
	id, err := parseJobID(r.PathValue("id"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid job id")
		return
	}
	j, err := fn(r.Context(), id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "job not found")
			return
		}
		if errors.Is(err, store.ErrConflict) {
			writeJSONError(w, http.StatusConflict, conflictMsg)
			return
		}
		logAPIError(h.log, r, err, failOp)
		writeJSONError(w, http.StatusInternalServerError, failOp)
		return
	}
	writeJSON(w, http.StatusOK, encodeJobListItem(j, h.clock()))
}

func parseEventListFilters(q url.Values, opts *store.ListEventsOpts) string {
	opts.Input = q.Get("input")
	if err := store.CheckText("input", opts.Input); err != nil {
		return "invalid input"
	}
	opts.Source = q.Get("source")
	if err := store.CheckText("source", opts.Source); err != nil {
		return "invalid source"
	}
	if raw := q.Get("received_after"); raw != "" {
		t, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return "invalid received_after"
		}
		opts.ReceivedAfter = t.UTC()
	}
	if raw := q.Get("received_before"); raw != "" {
		t, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return "invalid received_before"
		}
		opts.ReceivedBefore = t.UTC()
	}
	if raw := q.Get("has_failed_jobs"); raw != "" {
		v, err := strconv.ParseBool(raw)
		if err != nil {
			return "invalid has_failed_jobs"
		}
		opts.HasFailedJobs = v
	}
	if !opts.ReceivedAfter.IsZero() && !opts.ReceivedBefore.IsZero() && !opts.ReceivedAfter.Before(opts.ReceivedBefore) {
		return "invalid received range"
	}
	return ""
}

func parseLimit(raw string) (int, error) {
	if raw == "" {
		return defaultAPILimit, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || strconv.Itoa(n) != raw {
		return 0, errInvalidLimit
	}
	if n == 0 {
		return defaultAPILimit, nil
	}
	if n > maxAPILimit {
		return maxAPILimit, nil
	}
	return n, nil
}

func parseCursorID(raw string) (int64, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 1 || strconv.FormatInt(id, 10) != raw {
		return 0, errInvalidCursorID
	}
	return id, nil
}

func parseJobID(raw string) (int64, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 1 || strconv.FormatInt(id, 10) != raw {
		return 0, errInvalidJobID
	}
	return id, nil
}

func validStoredJobState(s store.JobState) bool {
	switch s {
	case store.JobStatePending, store.JobStateRunning, store.JobStateCompleted,
		store.JobStateFailed, store.JobStateCancelled:
		return true
	}
	return false
}

var (
	errInvalidLimit    = errors.New("postkeepd: invalid limit")
	errInvalidCursorID = errors.New("postkeepd: invalid cursor id")
	errInvalidJobID    = errors.New("postkeepd: invalid job id")
	errAPIStoreNil     = errors.New("postkeepd: api store is nil")
	errAPIJobsNil      = errors.New("postkeepd: api job actions are nil")
)

type eventsListJSON struct {
	Events []eventListItemJSON `json:"events"`
	Total  int64               `json:"total"`
	Inputs []string            `json:"inputs"`
}

type eventListItemJSON struct {
	ID          int64     `json:"id"`
	CreatedAt   time.Time `json:"created_at"`
	Source      string    `json:"source"`
	Endpoint    string    `json:"endpoint"`
	ContentType string    `json:"content_type,omitempty"`
	// Method and Path are the stored :method / :path request-line
	// values (PK-87). They are always present; an event ingested
	// without those pseudo-headers yields empty strings.
	Method    string `json:"method"`
	Path      string `json:"path"`
	DedupeKey string `json:"dedupe_key,omitempty"`
	// DuplicateCount is how many redeliveries were folded into this event
	// (ADR-0007); the delivery count is DuplicateCount + 1.
	DuplicateCount int                `json:"duplicate_count"`
	JobCount       int64              `json:"job_count"`
	Outcome        store.EventOutcome `json:"outcome"`
}

type jobsListJSON struct {
	Jobs []jobListItemJSON `json:"jobs"`
}

type jobListItemJSON struct {
	ID           int64              `json:"id"`
	Queue        string             `json:"queue"`
	Kind         string             `json:"kind"`
	State        store.JobState     `json:"state"`
	DisplayState store.DisplayState `json:"display_state"`
	EventID      int64              `json:"event_id,omitempty"`
	Attempt      int                `json:"attempt"`
	MaxAttempts  int                `json:"max_attempts"`
	// OriginalMaxAttempts is the enqueue-time budget. Manual retry raises
	// max_attempts to attempt + original_max_attempts (ADR 0002), so a
	// max_attempts above it marks a manually retried job.
	OriginalMaxAttempts int       `json:"original_max_attempts"`
	ScheduledAt         time.Time `json:"scheduled_at"`
	LastError           string    `json:"last_error,omitempty"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

type queuesListJSON struct {
	Queues []queueListItemJSON `json:"queues"`
}

type queueListItemJSON struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Paused    bool      `json:"paused"`
	Depth     int64     `json:"depth"`
	Running   int64     `json:"running"`
	Failed    int64     `json:"failed"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type queueJSON struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Paused    bool      `json:"paused"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

type countsJSON struct {
	Events           int64         `json:"events"`
	Events24h        int64         `json:"events_24h"`
	Jobs             jobCountsJSON `json:"jobs"`
	Queues           int64         `json:"queues"`
	QueuesPaused     int64         `json:"queues_paused"`
	WebhookEndpoints int           `json:"webhook_endpoints"`
	RoutingRules     int           `json:"routing_rules"`
	HTTPTargets      int           `json:"http_targets"`
}

type jobCountsJSON struct {
	Scheduled int64 `json:"scheduled"`
	Available int64 `json:"available"`
	Running   int64 `json:"running"`
	Retrying  int64 `json:"retrying"`
	Completed int64 `json:"completed"`
	Failed    int64 `json:"failed"`
	Cancelled int64 `json:"cancelled"`
	Total     int64 `json:"total"`
}

func encodeEventListItem(ev store.Event, c store.EventJobCounts) eventListItemJSON {
	return eventListItemJSON{
		ID: ev.ID, CreatedAt: ev.CreatedAt, Source: ev.Source, Endpoint: ev.Endpoint,
		ContentType: ev.ContentType, Method: ev.Headers[webhook.MethodKey],
		Path: ev.Headers[webhook.PathKey], DedupeKey: ev.DedupeKey,
		DuplicateCount: ev.DuplicateCount, JobCount: c.Total, Outcome: store.OutcomeForEventJobs(c),
	}
}

func encodeJobListItem(j store.Job, now time.Time) jobListItemJSON {
	out := jobListItemJSON{
		ID: j.ID, Queue: j.Queue, Kind: j.Kind, State: j.State,
		DisplayState: store.JobDisplayState(j, now),
		Attempt:      j.Attempt, MaxAttempts: j.MaxAttempts, OriginalMaxAttempts: j.OriginalMaxAttempts,
		ScheduledAt: j.ScheduledAt, LastError: j.LastError,
		CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt,
	}
	if j.EventID != nil {
		out.EventID = *j.EventID
	}
	return out
}

func encodeQueueListItem(q store.QueueStats) queueListItemJSON {
	return queueListItemJSON{
		ID: q.ID, Name: q.Name, Paused: q.Paused,
		Depth: q.Depth, Running: q.Running, Failed: q.Failed,
		CreatedAt: q.CreatedAt, UpdatedAt: q.UpdatedAt,
	}
}

func encodeQueueJSON(q store.Queue) queueJSON {
	return queueJSON{ID: q.ID, Name: q.Name, Paused: q.Paused, CreatedAt: q.CreatedAt, UpdatedAt: q.UpdatedAt}
}

func encodeJobCounts(c store.JobCounts) jobCountsJSON {
	return jobCountsJSON{
		Scheduled: c.Scheduled, Available: c.Available, Running: c.Running, Retrying: c.Retrying,
		Completed: c.Completed, Failed: c.Failed, Cancelled: c.Cancelled, Total: c.Total,
	}
}
