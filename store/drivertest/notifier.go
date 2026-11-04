package drivertest

import (
	"context"
	"errors"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

var notifierCases = []testCase{
	{"NotifyWakesWaiter", testNotifyWakes},
	{"NotifyWakesAllWaiters", testNotifyWakesAll},
	{"WaitCancelled", testWaitCancelled},
	{"WaitDeadline", testWaitDeadline},
}

// waitTimeout bounds every blocking step so a broken driver fails instead of hanging.
const waitTimeout = 10 * time.Second

// startWaiters starts n goroutines blocked in Wait and returns a channel of
// their results.
func startWaiters(t *testing.T, s store.Store, n int) <-chan error {
	t.Helper()
	wctx, cancel := context.WithTimeout(ctx(t), waitTimeout)
	t.Cleanup(cancel)
	done := make(chan error, n)
	for range n {
		go func() { done <- s.Wait(wctx) }()
	}
	return done
}

// notifyUntil calls Notify repeatedly until n waiters have returned, since a
// waiter may not have reached Wait when the first Notify fires. Returns the
// waiters' errors.
func notifyUntil(t *testing.T, s store.Store, done <-chan error, n int) []error {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(waitTimeout + time.Second)
	var errs []error
	if err := s.Notify(ctx(t)); err != nil {
		t.Fatalf("Notify: %v", err)
	}
	for len(errs) < n {
		select {
		case err := <-done:
			errs = append(errs, err)
		case <-tick.C:
			if err := s.Notify(ctx(t)); err != nil {
				t.Fatalf("Notify: %v", err)
			}
		case <-deadline:
			t.Fatalf("only %d of %d waiters woke", len(errs), n)
		}
	}
	return errs
}

func testNotifyWakes(t *testing.T, s store.Store) {
	// Notify with nobody waiting must not fail or block.
	if err := s.Notify(ctx(t)); err != nil {
		t.Fatalf("Notify without waiters: %v", err)
	}
	done := startWaiters(t, s, 1)
	for _, err := range notifyUntil(t, s, done, 1) {
		if err != nil {
			t.Fatalf("Wait returned %v after Notify, want nil", err)
		}
	}
}

func testNotifyWakesAll(t *testing.T, s store.Store) {
	const n = 4
	done := startWaiters(t, s, n)
	for _, err := range notifyUntil(t, s, done, n) {
		if err != nil {
			t.Fatalf("Wait returned %v after Notify, want nil", err)
		}
	}
}

func testWaitCancelled(t *testing.T, s store.Store) {
	t.Run("already cancelled", func(t *testing.T) {
		c, cancel := context.WithCancel(ctx(t))
		cancel()
		if err := s.Wait(c); !errors.Is(err, context.Canceled) {
			t.Fatalf("Wait(cancelled) = %v, want context.Canceled", err)
		}
	})
	t.Run("cancelled while blocked", func(t *testing.T) {
		c, cancel := context.WithCancel(ctx(t))
		done := make(chan error, 1)
		go func() { done <- s.Wait(c) }()
		time.Sleep(20 * time.Millisecond)
		cancel()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("Wait = %v, want context.Canceled", err)
			}
		case <-time.After(waitTimeout):
			t.Fatal("Wait did not return after cancel")
		}
	})
}

func testWaitDeadline(t *testing.T, s store.Store) {
	c, cancel := context.WithTimeout(ctx(t), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	err := s.Wait(c)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("Wait = %v, want context.DeadlineExceeded", err)
	}
	if time.Since(start) > waitTimeout {
		t.Fatalf("Wait overran its deadline")
	}
}
