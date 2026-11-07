package forward_test

import (
	"context"
	"net/http"
	"sync"
	"testing"
)

// Parker review 1, P2: mutating the map returned by Target() (or the
// caller's original input map) never changes what Do sends.
func TestTargetHeadersAreACopy(t *testing.T) {
	srv := newRecorder(t, nil)
	input := map[string]string{"X-Keep": "orig", "X-Drop-Me": "still-here"}
	tg := localTarget("copy", srv.URL)
	tg.Headers = input
	f := mustNew(t, tg)

	// Mutate the original input map.
	input["X-Keep"] = "input-mutated"
	delete(input, "X-Drop-Me")
	input["Authorization"] = "Bearer input-injected"

	// Mutate the accessor's copy: modify, delete, add (including headers
	// validation forbids or that were never configured).
	got := f.Target()
	got.Headers["X-Keep"] = "accessor-mutated"
	delete(got.Headers, "X-Drop-Me")
	got.Headers["Authorization"] = "Bearer accessor-injected"
	got.Headers["Transfer-Encoding"] = "chunked"
	got.Headers["Proxy-Authorization"] = "Basic injected"

	if _, err := f.Do(context.Background(), []byte("x")); err != nil {
		t.Fatal(err)
	}
	h := srv.last(t).Header
	if h.Get("X-Keep") != "orig" || h.Get("X-Drop-Me") != "still-here" {
		t.Fatalf("configured headers changed: %v", h)
	}
	for _, k := range []string{"Authorization", "Proxy-Authorization"} {
		if v := h.Get(k); v != "" {
			t.Fatalf("%s injected after validation: %q", k, v)
		}
	}
	if fresh := f.Target().Headers; len(fresh) != 2 || fresh["X-Keep"] != "orig" {
		t.Fatalf("Target() after mutation = %v", fresh)
	}
}

// Parker review 1, P2: accessor-copy mutations run concurrently with Do;
// run with -race (CI falls back to no -race on the Pi runner).
func TestTargetHeadersConcurrentWithDo(t *testing.T) {
	srv := newRecorder(t, func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	tg := localTarget("race", srv.URL)
	tg.Headers = map[string]string{"X-Keep": "orig"}
	f := mustNew(t, tg)

	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for i := range 50 {
				h := f.Target().Headers
				h["X-Keep"] = "mutated"
				delete(h, "X-Keep")
				h["Connection"] = "close"
				h["X-Extra"] = string(rune('a' + i%26))
			}
		})
		wg.Go(func() {
			for range 10 {
				if _, err := f.Do(context.Background(), []byte("x")); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	wg.Wait()

	srv.mu.Lock()
	defer srv.mu.Unlock()
	for _, r := range srv.reqs {
		if r.Header.Get("X-Keep") != "orig" || r.Header.Get("X-Extra") != "" {
			t.Fatalf("request headers changed: %v", r.Header)
		}
	}
}
