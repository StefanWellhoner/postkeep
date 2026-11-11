package store

import (
	"testing"
	"time"
)

func TestJobDisplayState(t *testing.T) {
	now := time.Date(2026, 11, 11, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		job  Job
		want DisplayState
	}{
		{
			name: "pending never tried and due",
			job:  Job{State: JobStatePending, Attempt: 0, ScheduledAt: now},
			want: DisplayStateAvailable,
		},
		{
			name: "pending never tried and overdue",
			job:  Job{State: JobStatePending, Attempt: 0, ScheduledAt: now.Add(-time.Minute)},
			want: DisplayStateAvailable,
		},
		{
			name: "pending never tried and scheduled later",
			job:  Job{State: JobStatePending, Attempt: 0, ScheduledAt: now.Add(time.Hour)},
			want: DisplayStateScheduled,
		},
		{
			name: "pending retry due now",
			job:  Job{State: JobStatePending, Attempt: 1, ScheduledAt: now},
			want: DisplayStateAvailable,
		},
		{
			name: "pending retry overdue",
			job:  Job{State: JobStatePending, Attempt: 2, ScheduledAt: now.Add(-time.Minute)},
			want: DisplayStateAvailable,
		},
		{
			name: "pending retry delayed by backoff",
			job:  Job{State: JobStatePending, Attempt: 2, ScheduledAt: now.Add(time.Minute)},
			want: DisplayStateRetrying,
		},
		{name: "running", job: Job{State: JobStateRunning, Attempt: 1}, want: DisplayStateRunning},
		{name: "completed", job: Job{State: JobStateCompleted, Attempt: 1}, want: DisplayStateCompleted},
		{name: "failed", job: Job{State: JobStateFailed, Attempt: 3}, want: DisplayStateFailed},
		{name: "cancelled", job: Job{State: JobStateCancelled, Attempt: 0}, want: DisplayStateCancelled},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := JobDisplayState(tt.job, now); got != tt.want {
				t.Fatalf("JobDisplayState = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestOutcomeForEventJobs(t *testing.T) {
	tests := []struct {
		name string
		c    EventJobCounts
		want EventOutcome
	}{
		{name: "no jobs", c: EventJobCounts{}, want: EventOutcomeNoRuleMatched},
		{name: "all completed", c: EventJobCounts{Total: 2}, want: EventOutcomeAllSucceeded},
		{name: "unfinished only", c: EventJobCounts{Total: 2, Unfinished: 2}, want: EventOutcomeJobsPending},
		{name: "mixed unfinished and completed", c: EventJobCounts{Total: 3, Unfinished: 1}, want: EventOutcomeJobsPending},
		{name: "some failed", c: EventJobCounts{Total: 2, Failed: 1}, want: EventOutcomeSomeFailed},
		{name: "failed wins over unfinished", c: EventJobCounts{Total: 3, Unfinished: 1, Failed: 1}, want: EventOutcomeSomeFailed},
		{name: "cancelled only", c: EventJobCounts{Total: 1, Cancelled: 1}, want: EventOutcomeCancelled},
		{name: "all cancelled", c: EventJobCounts{Total: 2, Cancelled: 2}, want: EventOutcomeCancelled},
		{name: "succeeded and cancelled", c: EventJobCounts{Total: 2, Cancelled: 1}, want: EventOutcomeAllSucceeded},
		{name: "failed and cancelled", c: EventJobCounts{Total: 2, Failed: 1, Cancelled: 1}, want: EventOutcomeSomeFailed},
		{name: "unfinished and cancelled", c: EventJobCounts{Total: 2, Unfinished: 1, Cancelled: 1}, want: EventOutcomeJobsPending},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := OutcomeForEventJobs(tt.c); got != tt.want {
				t.Fatalf("OutcomeForEventJobs = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestValidDisplayState(t *testing.T) {
	for _, s := range []DisplayState{
		DisplayStateScheduled, DisplayStateAvailable, DisplayStateRetrying,
		DisplayStateRunning, DisplayStateCompleted, DisplayStateFailed,
		DisplayStateCancelled,
	} {
		if !ValidDisplayState(s) {
			t.Fatalf("ValidDisplayState(%q) = false", s)
		}
	}
	for _, s := range []DisplayState{"", "pending", "Scheduled", "unknown"} {
		if ValidDisplayState(s) {
			t.Fatalf("ValidDisplayState(%q) = true", s)
		}
	}
}
