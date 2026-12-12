package store

import "time"

// JobState is the lifecycle state of a job. Names are Postkeep-owned.
type JobState string

const (
	JobStatePending   JobState = "pending"   // ready to claim (includes retry-due)
	JobStateRunning   JobState = "running"   // claimed under an active lease
	JobStateCompleted JobState = "completed" // finished successfully
	JobStateFailed    JobState = "failed"    // exhausted retries or permanently failed
	JobStateCancelled JobState = "cancelled" // cancelled by operator or API
)

// Event is a retained ingested event in the event log.
type Event struct {
	ID          int64
	CreatedAt   time.Time
	Source      string // e.g. "webhook"
	Endpoint    string // named input endpoint
	ContentType string
	Headers     map[string]string // flattened; multi-value headers joined by the source
	Body        []byte
	DedupeKey   string // optional; a non-empty key suppresses redeliveries (ADR-0007)
	// DuplicateCount is how many redeliveries with the same non-empty
	// (Source, Endpoint, DedupeKey) were folded into this event instead of
	// being stored. The delivery count is DuplicateCount + 1.
	DuplicateCount int
}

// NewEvent is the insert payload for EventStore.Insert.
type NewEvent struct {
	Source      string
	Endpoint    string
	ContentType string
	Headers     map[string]string
	Body        []byte
	DedupeKey   string
	// CreatedAt is optional; zero means the driver sets it at insert time.
	CreatedAt time.Time
}

// EventCursor is a keyset cursor for listing events newest-first.
// A page continues with rows where (CreatedAt, ID) is strictly before this cursor.
type EventCursor struct {
	CreatedAt time.Time
	ID        int64
}

// ListEventsOpts controls EventStore.ListEvents and CountEventsMatching.
// Limit <= 0 means the driver default. Limit and Before are ignored by
// CountEventsMatching.
type ListEventsOpts struct {
	Before         *EventCursor // nil = start from newest
	Limit          int
	Input          string    // exact event Endpoint match; empty = any
	Source         string    // exact event Source match (e.g. "webhook"); empty = any
	ReceivedAfter  time.Time // inclusive lower bound on CreatedAt; zero = none
	ReceivedBefore time.Time // exclusive upper bound on CreatedAt; zero = none
	HasFailedJobs  bool      // when true, only events with at least one failed job
}

// Job is a unit of work on a named queue.
type Job struct {
	ID                  int64
	Queue               string
	Kind                string // worker kind name
	Args                []byte // opaque JSON/bytes for the worker
	State               JobState
	EventID             *int64 // nil when enqueued without an event
	Attempt             int    // current attempt number (1-based while running/after)
	MaxAttempts         int
	OriginalMaxAttempts int       // enqueue-time budget; unchanged by manual retry
	ScheduledAt         time.Time // when the job becomes claimable
	LeaseOwner          string
	LeaseExpiresAt      *time.Time
	LastError           string
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// NewJob is the insert payload for JobStore.Enqueue.
type NewJob struct {
	Queue       string
	Kind        string
	Args        []byte
	EventID     *int64
	MaxAttempts int
	// ScheduledAt zero means claimable immediately (driver uses now).
	ScheduledAt time.Time
}

// ClaimOpts controls JobStore.Claim.
type ClaimOpts struct {
	Queue    string
	WorkerID string
	Lease    time.Duration
	Limit    int // max jobs to claim; <= 0 means 1
}

// AttemptMeta is optional metadata recorded on a job attempt at finalization.
// The zero value means no HTTP metadata and no output; drivers store a NULL
// http_status (never 0) in that case.
type AttemptMeta struct {
	Output []byte // optional worker output recorded on the attempt
	// HTTPStatus is the HTTP status of a forwarding attempt. Nil (or 0)
	// means no HTTP response was received; drivers must store NULL, not 0.
	HTTPStatus *int
	// OutputTruncated is true if capture already dropped bytes. Drivers
	// also set the stored flag when they enforce MaxAttemptOutputBytes.
	OutputTruncated bool
}

// CompleteOpts is the payload for JobStore.Complete.
type CompleteOpts struct {
	JobID    int64
	WorkerID string // must still hold the lease
	Attempt  int    // must still be the claim attempt
	AttemptMeta
}

// FailOpts is the payload for JobStore.Fail.
type FailOpts struct {
	JobID      int64
	WorkerID   string // must still hold the lease
	Attempt    int    // must still be the claim attempt
	Error      string
	RetryAt    *time.Time // nil = no more retries (move to failed)
	MaxAttempt bool       // if true, force JobStateFailed regardless of RetryAt
	AttemptMeta
}

// ExtendLeaseOpts is the payload for JobStore.ExtendLease.
type ExtendLeaseOpts struct {
	JobID    int64
	WorkerID string
	Lease    time.Duration
}

// JobCursor is a keyset cursor for listing jobs newest-first by CreatedAt, ID.
type JobCursor struct {
	CreatedAt time.Time
	ID        int64
}

// ListJobsOpts controls JobStore.List.
type ListJobsOpts struct {
	Queue        string       // empty = all queues
	State        JobState     // empty = all stored states
	Kind         string       // empty = all kinds
	DisplayState DisplayState // empty = no display-state filter
	Before       *JobCursor   // nil = start from newest
	Limit        int
	// Now is the clock used to split pending jobs when DisplayState is set.
	// Zero means the driver uses its own clock.
	Now time.Time
}

// Attempt is one execution attempt of a job (appended on Complete/Fail).
// StartedAt/FinishedAt are the claim and finalization timestamps and define
// the attempt's duration; there is no separate HTTP-duration column.
type Attempt struct {
	ID         int64
	JobID      int64
	Number     int // 1-based attempt number
	StartedAt  time.Time
	FinishedAt time.Time
	Error      string
	Output     []byte
	// HTTPStatus is nil when the attempt had no HTTP response (generic
	// workers, rescue, missing events, or a network failure before a
	// response). It is never 0.
	HTTPStatus *int
	// OutputTruncated is true if capture or persistence dropped bytes.
	// Truncation does not prove the response was otherwise complete.
	OutputTruncated bool
	// OutputOriginalSize is the size of Output as presented to
	// persistence, before the MaxAttemptOutputBytes cap. Nil when no
	// output metadata was recorded.
	OutputOriginalSize *int64
}

// Queue is a named work queue.
type Queue struct {
	ID        int64
	Name      string
	Paused    bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// QueueCursor is a keyset cursor for listing queues.
// Queue names are unique, so After is exclusive on Name; ID is ignored.
type QueueCursor struct {
	Name string
	ID   int64
}

// ListQueuesOpts controls QueueStore.List.
type ListQueuesOpts struct {
	After *QueueCursor // nil = start from first name; exclusive on Name
	Limit int
}

// JobCounts is a tally of jobs by display state.
type JobCounts struct {
	Scheduled int64
	Available int64
	Running   int64
	Retrying  int64
	Completed int64
	Failed    int64
	Cancelled int64
	Total     int64
}

// EventJobCounts is the per-event job tally used to derive EventOutcome.
type EventJobCounts struct {
	EventID    int64
	Total      int64
	Unfinished int64 // pending or running
	Failed     int64
	Cancelled  int64
}

// QueueStats is a queue plus the depth of work on it.
// Depth is the number of pending jobs (waiting, including scheduled and retrying).
type QueueStats struct {
	Queue
	Depth   int64 // pending jobs
	Running int64
	Failed  int64
}

// QueueCounts is a tally of queues.
type QueueCounts struct {
	Total  int64
	Paused int64
}
