package store

import (
	"testing"
)

func TestDeadLetterReasonOf(t *testing.T) {
	tests := []struct {
		name string
		job  Job
		want DeadLetterReason
	}{
		{"pending", Job{State: JobStatePending, Attempt: 1, MaxAttempts: 3, LastError: "x"}, ""},
		{"completed", Job{State: JobStateCompleted, Attempt: 1, MaxAttempts: 1}, ""},
		{"lease expired", Job{State: JobStateFailed, Attempt: 2, MaxAttempts: 2, LastError: LeaseExpiredError}, DeadLetterReasonLeaseExpired},
		{"permanent mid-budget", Job{State: JobStateFailed, Attempt: 1, MaxAttempts: 3, LastError: "boom"}, DeadLetterReasonPermanent},
		{"exhausted", Job{State: JobStateFailed, Attempt: 3, MaxAttempts: 3, LastError: "boom"}, DeadLetterReasonExhausted},
		// Permanent on the last attempt cannot be distinguished from exhausted.
		{"permanent on last attempt looks exhausted", Job{State: JobStateFailed, Attempt: 3, MaxAttempts: 3, LastError: "fatal"}, DeadLetterReasonExhausted},
		{"lease string wins over attempt", Job{State: JobStateFailed, Attempt: 1, MaxAttempts: 3, LastError: LeaseExpiredError}, DeadLetterReasonLeaseExpired},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DeadLetterReasonOf(tt.job); got != tt.want {
				t.Fatalf("DeadLetterReasonOf(%+v) = %q, want %q", tt.job, got, tt.want)
			}
		})
	}
}
