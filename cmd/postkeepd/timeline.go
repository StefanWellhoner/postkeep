package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/internal/redact"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// timelinePattern is the method-aware route for one event's timeline.
const timelinePattern = "GET /api/events/{id}/timeline"

// timelineLoader is the narrow Client surface the HTTP handler needs.
type timelineLoader interface {
	Timeline(ctx context.Context, eventID int64, opts postkeep.TimelineOpts) (postkeep.Timeline, error)
}

// timelineHandler serves GET /api/events/{id}/timeline.
//
// The JSON body is shaped for the UI:
//
//   - event: the arrival (id, created_at, source, endpoint, content_type,
//     headers, body, dedupe_key). body is a standard JSON base64 string.
//   - matches: current routing rules that match the event, in rule order.
//   - jobs: the event's jobs (oldest first) with their attempts. Each
//     attempt includes status, error, http_status (omitted when there was
//     no HTTP response), output (base64), output_truncated,
//     output_original_size, and output_omitted.
//   - entries: chronological steps (arrival, match, job, attempt). Only
//     the field matching kind is set. Job entries carry the job's state at
//     load time and do not nest attempts (those follow as attempt entries
//     and also appear under jobs).
//   - truncated: true when jobs, attempts, or in-memory output were
//     dropped to stay within TimelineOpts (defaults: 64 jobs, 32 attempts
//     per job, 256 KiB of output).
//
// A missing or non-positive id returns 400 {"error":"invalid event id"}.
// An unknown event returns 404 {"error":"event not found"}.
type timelineHandler struct {
	load timelineLoader
	opts postkeep.TimelineOpts
	log  zerolog.Logger
	// redact masks secret header values in the response; nil means the
	// built-in defaults only.
	redact *redact.Redactor
}

func (h timelineHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	id, err := parseEventID(r.PathValue("id"))
	if err != nil {
		writeJSONError(w, http.StatusBadRequest, "invalid event id")
		return
	}
	if h.load == nil {
		h.logAPIError(r, errors.New("postkeepd: timeline loader is nil"))
		writeJSONError(w, http.StatusInternalServerError, "timeline failed")
		return
	}
	tl, err := h.load.Timeline(r.Context(), id, h.opts)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeJSONError(w, http.StatusNotFound, "event not found")
			return
		}
		h.logAPIError(r, err)
		writeJSONError(w, http.StatusInternalServerError, "timeline failed")
		return
	}
	writeJSON(w, http.StatusOK, newTimelineResponse(h.redact, tl))
}

// logAPIError records a 500: the error and route only, never headers or bodies.
func (h timelineHandler) logAPIError(r *http.Request, err error) {
	h.log.Error().Err(err).Str("route", r.Method+" "+r.URL.Path).Int("status", http.StatusInternalServerError).Msg("timeline failed")
}

func parseEventID(raw string) (int64, error) {
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id < 1 || strconv.FormatInt(id, 10) != raw {
		return 0, errInvalidEventID
	}
	return id, nil
}

var errInvalidEventID = errors.New("postkeepd: invalid event id")

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeJSONError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, timelineErrorJSON{Error: msg})
}

type timelineErrorJSON struct {
	Error string `json:"error"`
}

type timelineResponseJSON struct {
	Event     timelineEventJSON   `json:"event"`
	Matches   []timelineRuleJSON  `json:"matches"`
	Jobs      []timelineJobJSON   `json:"jobs"`
	Entries   []timelineEntryJSON `json:"entries"`
	Truncated bool                `json:"truncated"`
}

type timelineEventJSON struct {
	ID          int64             `json:"id"`
	CreatedAt   time.Time         `json:"created_at"`
	Source      string            `json:"source"`
	Endpoint    string            `json:"endpoint"`
	ContentType string            `json:"content_type,omitempty"`
	Headers     map[string]string `json:"headers"`
	Body        []byte            `json:"body"`
	DedupeKey   string            `json:"dedupe_key,omitempty"`
	// DuplicateCount is how many redeliveries were folded into this event
	// (ADR-0007); the delivery count is DuplicateCount + 1.
	DuplicateCount int `json:"duplicate_count"`
}

type timelineRuleJSON struct {
	Name        string            `json:"name,omitempty"`
	Source      string            `json:"source"`
	Endpoint    string            `json:"endpoint,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Kind        string            `json:"kind"`
	Queue       string            `json:"queue"`
	MaxAttempts int               `json:"max_attempts,omitempty"`
}

// timelineJobInfoJSON is a job's state at load time, without attempts.
// Job entries on the timeline use this shape; the jobs array adds attempts.
type timelineJobInfoJSON struct {
	ID          int64          `json:"id"`
	Queue       string         `json:"queue"`
	Kind        string         `json:"kind"`
	State       store.JobState `json:"state"`
	EventID     int64          `json:"event_id,omitempty"`
	Attempt     int            `json:"attempt"`
	MaxAttempts int            `json:"max_attempts"`
	// OriginalMaxAttempts is the enqueue-time budget (see jobListItemJSON).
	OriginalMaxAttempts int       `json:"original_max_attempts"`
	ScheduledAt         time.Time `json:"scheduled_at"`
	LastError           string    `json:"last_error,omitempty"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
}

type timelineJobJSON struct {
	timelineJobInfoJSON
	Attempts []timelineAttemptJSON `json:"attempts"`
}

type timelineAttemptJSON struct {
	ID                 int64     `json:"id"`
	JobID              int64     `json:"job_id"`
	Number             int       `json:"number"`
	StartedAt          time.Time `json:"started_at"`
	FinishedAt         time.Time `json:"finished_at"`
	Error              string    `json:"error,omitempty"`
	Output             []byte    `json:"output"`
	HTTPStatus         *int      `json:"http_status,omitempty"`
	OutputTruncated    bool      `json:"output_truncated"`
	OutputOriginalSize *int64    `json:"output_original_size,omitempty"`
	OutputOmitted      bool      `json:"output_omitted"`
}

type timelineMatchJSON struct {
	Rule  timelineRuleJSON `json:"rule"`
	JobID int64            `json:"job_id"`
}

type timelineEntryJSON struct {
	Kind    postkeep.TimelineKind `json:"kind"`
	At      time.Time             `json:"at"`
	Event   *timelineEventJSON    `json:"event,omitempty"`
	Match   *timelineMatchJSON    `json:"match,omitempty"`
	Job     *timelineJobInfoJSON  `json:"job,omitempty"`
	Attempt *timelineAttemptJSON  `json:"attempt,omitempty"`
}

func newTimelineResponse(rd *redact.Redactor, tl postkeep.Timeline) timelineResponseJSON {
	omitted := omittedAttempts(tl)
	jobs := make([]timelineJobJSON, 0, len(tl.Jobs))
	for _, j := range tl.Jobs {
		jobs = append(jobs, encodeTimelineJob(j, omitted))
	}
	entries := make([]timelineEntryJSON, 0, len(tl.Entries))
	for _, e := range tl.Entries {
		entries = append(entries, encodeTimelineEntry(rd, e, omitted))
	}
	return timelineResponseJSON{
		Event:     encodeTimelineEvent(rd, tl.Event),
		Matches:   encodeTimelineRules(rd, tl.Matches),
		Jobs:      jobs,
		Entries:   entries,
		Truncated: tl.Truncated,
	}
}

func encodeTimelineEvent(rd *redact.Redactor, ev store.Event) timelineEventJSON {
	body := ev.Body
	if body == nil {
		body = []byte{}
	}
	return timelineEventJSON{
		ID: ev.ID, CreatedAt: ev.CreatedAt, Source: ev.Source, Endpoint: ev.Endpoint,
		ContentType: ev.ContentType, Headers: rd.Headers(ev.Headers), Body: body, DedupeKey: ev.DedupeKey,
		DuplicateCount: ev.DuplicateCount,
	}
}

func encodeTimelineRules(rd *redact.Redactor, rules []postkeep.Rule) []timelineRuleJSON {
	out := make([]timelineRuleJSON, 0, len(rules))
	for _, r := range rules {
		out = append(out, encodeTimelineRule(rd, r))
	}
	return out
}

func encodeTimelineRule(rd *redact.Redactor, r postkeep.Rule) timelineRuleJSON {
	return timelineRuleJSON{
		Name: r.Name, Source: r.Source, Endpoint: r.Endpoint, Headers: rd.OptionalHeaders(r.Headers),
		Kind: r.Kind, Queue: r.Queue, MaxAttempts: r.MaxAttempts,
	}
}

func encodeTimelineJobInfo(j store.Job) timelineJobInfoJSON {
	out := timelineJobInfoJSON{
		ID: j.ID, Queue: j.Queue, Kind: j.Kind, State: j.State,
		Attempt: j.Attempt, MaxAttempts: j.MaxAttempts, OriginalMaxAttempts: j.OriginalMaxAttempts,
		ScheduledAt: j.ScheduledAt, LastError: j.LastError,
		CreatedAt: j.CreatedAt, UpdatedAt: j.UpdatedAt,
	}
	if j.EventID != nil {
		out.EventID = *j.EventID
	}
	return out
}

func encodeTimelineJob(j postkeep.TimelineJob, omitted map[attemptRef]bool) timelineJobJSON {
	out := timelineJobJSON{timelineJobInfoJSON: encodeTimelineJobInfo(j.Job), Attempts: []timelineAttemptJSON{}}
	for _, a := range j.Attempts {
		out.Attempts = append(out.Attempts, encodeTimelineAttempt(a, omitted[attemptRef{jobID: a.JobID, number: a.Number}]))
	}
	return out
}

func encodeTimelineAttempt(a store.Attempt, outputOmitted bool) timelineAttemptJSON {
	out := a.Output
	if out == nil {
		out = []byte{}
	}
	return timelineAttemptJSON{
		ID: a.ID, JobID: a.JobID, Number: a.Number,
		StartedAt: a.StartedAt, FinishedAt: a.FinishedAt, Error: a.Error,
		Output: out, HTTPStatus: a.HTTPStatus, OutputTruncated: a.OutputTruncated,
		OutputOriginalSize: a.OutputOriginalSize, OutputOmitted: outputOmitted,
	}
}

func encodeTimelineEntry(rd *redact.Redactor, e postkeep.TimelineEntry, omitted map[attemptRef]bool) timelineEntryJSON {
	out := timelineEntryJSON{Kind: e.Kind, At: e.At}
	switch e.Kind {
	case postkeep.TimelineKindArrival:
		if e.Event != nil {
			ev := encodeTimelineEvent(rd, *e.Event)
			out.Event = &ev
		}
	case postkeep.TimelineKindMatch:
		if e.Match != nil {
			out.Match = &timelineMatchJSON{Rule: encodeTimelineRule(rd, e.Match.Rule), JobID: e.Match.JobID}
		}
	case postkeep.TimelineKindJob:
		if e.Job != nil {
			job := encodeTimelineJobInfo(*e.Job)
			out.Job = &job
		}
	case postkeep.TimelineKindAttempt:
		if e.Attempt != nil {
			a := encodeTimelineAttempt(*e.Attempt, e.OutputOmitted || omitted[attemptRef{jobID: e.Attempt.JobID, number: e.Attempt.Number}])
			out.Attempt = &a
		}
	}
	return out
}

type attemptRef struct {
	jobID  int64
	number int
}

func omittedAttempts(tl postkeep.Timeline) map[attemptRef]bool {
	out := map[attemptRef]bool{}
	for _, e := range tl.Entries {
		if e.Kind == postkeep.TimelineKindAttempt && e.OutputOmitted && e.Attempt != nil {
			out[attemptRef{jobID: e.Attempt.JobID, number: e.Attempt.Number}] = true
		}
	}
	return out
}
