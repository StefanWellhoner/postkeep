package store

import "time"

// DisplayState is the UI-facing job state. The stored JobState is unchanged;
// pending jobs are split into scheduled, available, or retrying from
// ScheduledAt and Attempt.
type DisplayState string

const (
	DisplayStateScheduled DisplayState = "scheduled"
	DisplayStateAvailable DisplayState = "available"
	DisplayStateRetrying  DisplayState = "retrying"
	DisplayStateRunning   DisplayState = "running"
	DisplayStateCompleted DisplayState = "completed"
	DisplayStateFailed    DisplayState = "failed"
	DisplayStateCancelled DisplayState = "cancelled"
)

// ValidDisplayState reports whether s is one of the defined display states.
func ValidDisplayState(s DisplayState) bool {
	switch s {
	case DisplayStateScheduled, DisplayStateAvailable, DisplayStateRetrying,
		DisplayStateRunning, DisplayStateCompleted, DisplayStateFailed,
		DisplayStateCancelled:
		return true
	}
	return false
}

// JobDisplayState returns the UI display state for j at now.
// now is an injected clock; the function never reads the wall clock itself.
//
// Pending jobs (Parker's derivation; stored JobState is unchanged):
//   - scheduled_at <= now: available (including a retry that is due)
//   - scheduled_at > now and attempt == 0: scheduled
//   - scheduled_at > now and attempt > 0: retrying (backoff still in the future)
//
// Every other stored state maps to the display state of the same name.
func JobDisplayState(j Job, now time.Time) DisplayState {
	switch j.State {
	case JobStatePending:
		if !j.ScheduledAt.After(now) {
			return DisplayStateAvailable
		}
		if j.Attempt > 0 {
			return DisplayStateRetrying
		}
		return DisplayStateScheduled
	case JobStateRunning:
		return DisplayStateRunning
	case JobStateCompleted:
		return DisplayStateCompleted
	case JobStateFailed:
		return DisplayStateFailed
	case JobStateCancelled:
		return DisplayStateCancelled
	default:
		return DisplayState(j.State)
	}
}

// EventOutcome is the list-page badge for an event, derived from its jobs.
type EventOutcome string

const (
	EventOutcomeNoRuleMatched EventOutcome = "no_rule_matched"
	EventOutcomeJobsPending   EventOutcome = "jobs_pending"
	EventOutcomeAllSucceeded  EventOutcome = "all_succeeded"
	EventOutcomeSomeFailed    EventOutcome = "some_failed"
	EventOutcomeCancelled     EventOutcome = "cancelled"
)

// OutcomeForEventJobs derives the list-page outcome from a job tally.
// No jobs means no rule matched. Any failed job wins over still-running work.
// Unfinished (pending or running) jobs with no failures are "jobs pending".
// cancelled is used only when every job of the event is cancelled.
// A mix of succeeded and cancelled stays all_succeeded.
func OutcomeForEventJobs(c EventJobCounts) EventOutcome {
	if c.Total == 0 {
		return EventOutcomeNoRuleMatched
	}
	if c.Failed > 0 {
		return EventOutcomeSomeFailed
	}
	if c.Unfinished > 0 {
		return EventOutcomeJobsPending
	}
	if c.Cancelled == c.Total {
		return EventOutcomeCancelled
	}
	return EventOutcomeAllSucceeded
}
