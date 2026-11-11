package postkeep

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// Defaults applied by LoadTimeline and Client.Timeline when the matching
// TimelineOpts field is zero or negative.
const (
	// DefaultTimelineMaxJobs caps how many of an event's jobs (oldest
	// first) are included in a timeline.
	DefaultTimelineMaxJobs = 64
	// DefaultTimelineMaxAttemptsPerJob caps how many attempts (oldest
	// first) are included for each job.
	DefaultTimelineMaxAttemptsPerJob = 32
	// DefaultTimelineMaxOutputBytes caps how much attempt output is kept
	// in memory across the timeline. Attempt status, error and HTTP
	// status are always kept; output that would exceed the cap is
	// omitted.
	DefaultTimelineMaxOutputBytes = 256 << 10
)

// TimelineKind names one kind of chronological timeline entry.
type TimelineKind string

const (
	TimelineKindArrival TimelineKind = "arrival"
	TimelineKindMatch   TimelineKind = "match"
	TimelineKindJob     TimelineKind = "job"
	TimelineKindAttempt TimelineKind = "attempt"
)

// TimelineOpts caps how much history LoadTimeline and Client.Timeline
// assemble. The zero value uses the DefaultTimeline* constants.
// LoadTimeline requests MaxJobs+1 and MaxAttemptsPerJob+1 rows from the
// store so Truncated stays correct when the query is bounded, then applies
// the caps to the assembled result.
type TimelineOpts struct {
	MaxJobs           int
	MaxAttemptsPerJob int
	MaxOutputBytes    int
}

// TimelineStore is the narrow store surface needed to assemble one event's
// timeline. store.Store satisfies it.
type TimelineStore interface {
	GetEvent(ctx context.Context, id int64) (store.Event, error)
	ListJobsByEvent(ctx context.Context, eventID int64, limit int) ([]store.Job, error)
	ListAttempts(ctx context.Context, jobID int64, limit int) ([]store.Attempt, error)
}

// readTxStore is an optional driver capability for a consistent read-only
// snapshot that does not take the writer lock. The SQLite driver
// implements it on the WAL reader pool.
type readTxStore interface {
	WithReadTx(ctx context.Context, fn func(store.Store) error) error
}

// Timeline is the assembled history of one retained event.
//
// Event is the arrival (input, time, headers and body). Matches are the
// supplied rules that currently match Event, in the order they were given
// (AddRule order when loaded through Client.Timeline). Rules are not
// persisted, so Matches is the live rule set, not a historical log.
//
// Entries is chronological: arrival, then a match and job at each job's
// CreatedAt (including jobs created by Replay), then each attempt at its
// FinishedAt. A job entry carries the job's state at load time — the final
// state once the job has finished. When jobs or attempts were dropped to
// stay within TimelineOpts, Truncated is true. Jobs lists the same jobs
// with their attempts for convenient per-job access.
type Timeline struct {
	Event     store.Event
	Matches   []Rule
	Jobs      []TimelineJob
	Entries   []TimelineEntry
	Truncated bool
}

// TimelineJob is one job linked to the event, with its attempts oldest-first
// and the job's state at load time.
type TimelineJob struct {
	Job      store.Job
	Attempts []store.Attempt
}

// TimelineMatch is a routing rule attributed to a job on the timeline.
type TimelineMatch struct {
	Rule  Rule
	JobID int64
}

// TimelineEntry is one step in an event's chronological history. Only the
// field matching Kind is set.
type TimelineEntry struct {
	Kind TimelineKind
	At   time.Time

	Event   *store.Event
	Match   *TimelineMatch
	Job     *store.Job
	Attempt *store.Attempt

	// OutputOmitted is set on attempt entries whose raw output was
	// dropped to stay within TimelineOpts.MaxOutputBytes. Status, error
	// and HTTP status remain.
	OutputOmitted bool
}

// LoadTimeline assembles the timeline for eventID from s. rules may be nil;
// matching rules are recorded on the result and attributed to jobs with the
// same kind and queue. Unknown events return a wrapped store.ErrNotFound.
func LoadTimeline(ctx context.Context, s TimelineStore, eventID int64, rules []Rule, opts TimelineOpts) (Timeline, error) {
	if s == nil {
		return Timeline{}, fmt.Errorf("postkeep: timeline event %d: nil store", eventID)
	}
	opts = normalizeTimelineOpts(opts)

	var (
		ev        store.Event
		jobs      []store.Job
		attempts  = map[int64][]store.Attempt{}
		truncated bool
		loadErr   error
	)
	load := func(ts TimelineStore) error {
		var err error
		ev, err = ts.GetEvent(ctx, eventID)
		if err != nil {
			return err
		}
		jobs, err = ts.ListJobsByEvent(ctx, eventID, opts.MaxJobs+1)
		if err != nil {
			return err
		}
		if len(jobs) > opts.MaxJobs {
			jobs = jobs[:opts.MaxJobs]
			truncated = true
		}
		for _, j := range jobs {
			atts, err := ts.ListAttempts(ctx, j.ID, opts.MaxAttemptsPerJob+1)
			if err != nil {
				return err
			}
			if len(atts) > opts.MaxAttemptsPerJob {
				atts = atts[:opts.MaxAttemptsPerJob]
				truncated = true
			}
			attempts[j.ID] = atts
		}
		return nil
	}

	switch st := s.(type) {
	case readTxStore:
		// Prefer a read-only snapshot so listing does not take the
		// writer's BEGIN IMMEDIATE lock.
		loadErr = st.WithReadTx(ctx, func(tx store.Store) error { return load(tx) })
	default:
		// No snapshot API: load as-is. Do not fall back to store.WithTx;
		// on SQLite that is BEGIN IMMEDIATE and would block writers.
		loadErr = load(s)
	}
	if loadErr != nil {
		return Timeline{}, fmt.Errorf("postkeep: timeline event %d: %w", eventID, loadErr)
	}

	tl := assembleTimeline(ev, jobs, attempts, rules, opts.MaxOutputBytes)
	tl.Truncated = truncated || tl.Truncated
	return tl, nil
}

// Timeline returns the assembled history of one retained event, including
// the Client's current matching rules. opts may be zero. Unknown events
// return a wrapped store.ErrNotFound.
func (c *Client) Timeline(ctx context.Context, eventID int64, opts TimelineOpts) (Timeline, error) {
	c.mu.RLock()
	rules := append([]Rule(nil), c.rules...)
	c.mu.RUnlock()
	return LoadTimeline(ctx, c.store, eventID, rules, opts)
}

func normalizeTimelineOpts(opts TimelineOpts) TimelineOpts {
	if opts.MaxJobs <= 0 {
		opts.MaxJobs = DefaultTimelineMaxJobs
	}
	if opts.MaxAttemptsPerJob <= 0 {
		opts.MaxAttemptsPerJob = DefaultTimelineMaxAttemptsPerJob
	}
	if opts.MaxOutputBytes <= 0 {
		opts.MaxOutputBytes = DefaultTimelineMaxOutputBytes
	}
	return opts
}

func assembleTimeline(ev store.Event, jobs []store.Job, attempts map[int64][]store.Attempt, rules []Rule, maxOutputBytes int) Timeline {
	matches := matchingRules(rules, ev)
	attributed := attributeMatches(matches, jobs)
	omitted := capAttemptOutputs(jobs, attempts, maxOutputBytes)

	tl := Timeline{
		Event:     ev,
		Matches:   matches,
		Jobs:      make([]TimelineJob, 0, len(jobs)),
		Entries:   make([]TimelineEntry, 0, 1+2*len(jobs)),
		Truncated: len(omitted) > 0,
	}

	evCopy := ev
	tl.Entries = append(tl.Entries, TimelineEntry{
		Kind:  TimelineKindArrival,
		At:    ev.CreatedAt,
		Event: &evCopy,
	})

	for i, j := range jobs {
		atts := attempts[j.ID]
		tl.Jobs = append(tl.Jobs, TimelineJob{Job: j, Attempts: atts})
		job := &tl.Jobs[len(tl.Jobs)-1]
		if m := attributed[i]; m != nil {
			mc := *m
			tl.Entries = append(tl.Entries, TimelineEntry{
				Kind:  TimelineKindMatch,
				At:    j.CreatedAt,
				Match: &mc,
			})
		}
		jCopy := j
		tl.Entries = append(tl.Entries, TimelineEntry{
			Kind: TimelineKindJob,
			At:   j.CreatedAt,
			Job:  &jCopy,
		})
		for k := range job.Attempts {
			a := &job.Attempts[k]
			tl.Entries = append(tl.Entries, TimelineEntry{
				Kind:          TimelineKindAttempt,
				At:            a.FinishedAt,
				Attempt:       a,
				OutputOmitted: omitted[attemptKey{jobID: a.JobID, number: a.Number}],
			})
		}
	}

	slices.SortStableFunc(tl.Entries, cmpTimelineEntry)
	return tl
}

type attemptKey struct {
	jobID  int64
	number int
}

// capAttemptOutputs drops attempt output that would exceed the budget,
// walking attempts in the same chronological order as timeline entries.
// It mutates the slices in attempts in place so Jobs and Entries can share
// them, and returns the attempts whose output was omitted.
func capAttemptOutputs(jobs []store.Job, attempts map[int64][]store.Attempt, maxOutputBytes int) map[attemptKey]bool {
	omitted := make(map[attemptKey]bool)
	if maxOutputBytes <= 0 {
		return omitted
	}
	type ref struct {
		at     time.Time
		jobID  int64
		number int
		a      *store.Attempt
	}
	refs := make([]ref, 0, len(jobs))
	for _, j := range jobs {
		atts := attempts[j.ID]
		for i := range atts {
			a := &atts[i]
			refs = append(refs, ref{at: a.FinishedAt, jobID: a.JobID, number: a.Number, a: a})
		}
		attempts[j.ID] = atts
	}
	slices.SortStableFunc(refs, func(a, b ref) int {
		if c := a.at.Compare(b.at); c != 0 {
			return c
		}
		if c := cmp.Compare(a.jobID, b.jobID); c != 0 {
			return c
		}
		return cmp.Compare(a.number, b.number)
	})
	used := 0
	for _, r := range refs {
		n := len(r.a.Output)
		if n == 0 {
			continue
		}
		if used+n <= maxOutputBytes {
			used += n
			continue
		}
		r.a.Output = nil
		omitted[attemptKey{jobID: r.jobID, number: r.number}] = true
	}
	return omitted
}

func matchingRules(rules []Rule, ev store.Event) []Rule {
	out := make([]Rule, 0, len(rules))
	for _, r := range rules {
		r = normalizeRule(r)
		if r.Matches(ev) {
			out = append(out, r)
		}
	}
	return out
}

func normalizeRule(r Rule) Rule {
	if r.Queue == "" {
		r.Queue = DefaultQueue
	}
	r.Headers = maps.Clone(r.Headers)
	return r
}

// attributeMatches pairs each job with a current matching rule of the same
// kind and queue. When several rules share a kind and queue, jobs are
// assigned round-robin in rule order so an ingest batch and a later Replay
// batch both line up with the rules that enqueued them. Jobs that no longer
// match any current rule get a nil slot.
func attributeMatches(matches []Rule, jobs []store.Job) []*TimelineMatch {
	out := make([]*TimelineMatch, len(jobs))
	used := make([]int, len(matches))
	for i, j := range jobs {
		best := -1
		for k, r := range matches {
			if r.Kind != j.Kind || r.Queue != j.Queue {
				continue
			}
			if best < 0 || used[k] < used[best] {
				best = k
			}
		}
		if best < 0 {
			continue
		}
		used[best]++
		out[i] = &TimelineMatch{Rule: matches[best], JobID: j.ID}
	}
	return out
}

func cmpTimelineEntry(a, b TimelineEntry) int {
	if c := a.At.Compare(b.At); c != 0 {
		return c
	}
	if c := cmp.Compare(kindRank(a.Kind), kindRank(b.Kind)); c != 0 {
		return c
	}
	if c := cmp.Compare(entryJobID(a), entryJobID(b)); c != 0 {
		return c
	}
	if a.Kind == TimelineKindAttempt && b.Kind == TimelineKindAttempt {
		return cmp.Compare(attemptNumber(a), attemptNumber(b))
	}
	return 0
}

func kindRank(k TimelineKind) int {
	switch k {
	case TimelineKindArrival:
		return 0
	case TimelineKindMatch:
		return 1
	case TimelineKindJob:
		return 2
	case TimelineKindAttempt:
		return 3
	default:
		return 4
	}
}

func entryJobID(e TimelineEntry) int64 {
	switch e.Kind {
	case TimelineKindMatch:
		if e.Match != nil {
			return e.Match.JobID
		}
	case TimelineKindJob:
		if e.Job != nil {
			return e.Job.ID
		}
	case TimelineKindAttempt:
		if e.Attempt != nil {
			return e.Attempt.JobID
		}
	}
	return 0
}

func attemptNumber(e TimelineEntry) int {
	if e.Attempt != nil {
		return e.Attempt.Number
	}
	return 0
}
