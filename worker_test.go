package postkeep

import (
	"testing"
	"time"
)

func TestHandlerTimeoutJustUnderLease(t *testing.T) {
	tests := []struct {
		name  string
		lease time.Duration
		want  time.Duration
	}{
		{"default lease subtracts a second", 5 * time.Minute, 5*time.Minute - time.Second},
		{"short lease uses 90 percent", 2 * time.Second, 1800 * time.Millisecond},
		{"millisecond lease stays positive", time.Millisecond, time.Millisecond * 9 / 10},
		{"zero lease is unchanged", 0, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := handlerTimeout(tt.lease)
			if got != tt.want {
				t.Fatalf("handlerTimeout(%v) = %v, want %v", tt.lease, got, tt.want)
			}
			if tt.lease > 0 && got >= tt.lease {
				t.Fatalf("handlerTimeout(%v) = %v, want strictly under the lease", tt.lease, got)
			}
		})
	}
}
