package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// PK-33 end-to-end acceptance: webhook in → forwarded to a test endpoint;
// a failing endpoint shows automatic retries on the timeline; manual retry
// then succeeds. The pieces already landed in PK-34, PK-35, PK-37/PK-39
// and PK-41/PK-89/PK-90; this test is the umbrella path over postkeepd's
// HTTP surfaces.
func TestPostkeepdHTTPTargetEndToEnd(t *testing.T) {
	var hits atomic.Int32
	seen := make(chan string, 8)
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		seen <- string(b)
		if hits.Add(1) <= 2 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, "nope")
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(sink.Close)

	base, _, stop := startServerWith(t, "    - name: open\n",
		fmt.Sprintf("targets:\n  - name: sink\n    url: %q\n    allow_private_networks: true\n", sink.URL)+
			"routing:\n  rules:\n    - name: to-sink\n      source: webhook\n      endpoint: open\n      kind: forward.sink\n      max_attempts: 2\n")

	const body = `{"hello":"e2e"}`
	post, err := http.Post(base+"/in/open", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var ack struct {
		EventID int64 `json:"event_id"`
	}
	if post.StatusCode != http.StatusAccepted {
		b, _ := io.ReadAll(post.Body)
		_ = post.Body.Close()
		t.Fatalf("POST /in/open: %d %s", post.StatusCode, b)
	}
	if err := json.NewDecoder(post.Body).Decode(&ack); err != nil || ack.EventID == 0 {
		_ = post.Body.Close()
		t.Fatalf("decode event_id: %v %+v", err, ack)
	}
	_ = post.Body.Close()

	// Automatic retries: first two deliveries fail (502). DefaultRetryBackoff
	// waits 1s after attempt 1; allow the same 20s window as the PK-34
	// forward test because finalize can lag on a busy Pi runner.
	failed := waitTimeline(t, base, ack.EventID, 20*time.Second, func(tl timelineResponseJSON) bool {
		return len(tl.Jobs) == 1 && tl.Jobs[0].State == store.JobStateFailed && len(tl.Jobs[0].Attempts) == 2
	})

	wantKinds := []postkeep.TimelineKind{
		postkeep.TimelineKindArrival,
		postkeep.TimelineKindMatch,
		postkeep.TimelineKindJob,
		postkeep.TimelineKindAttempt,
		postkeep.TimelineKindAttempt,
	}
	if got := entryKinds(failed); fmt.Sprint(got) != fmt.Sprint(wantKinds) {
		t.Fatalf("kinds after exhaustion = %v, want %v", got, wantKinds)
	}
	if failed.Event.ID != ack.EventID || string(failed.Event.Body) != body {
		t.Fatalf("event = %+v, want id %d body %s", failed.Event, ack.EventID, body)
	}
	if len(failed.Matches) != 1 || failed.Matches[0].Name != "to-sink" || failed.Matches[0].Kind != "forward.sink" {
		t.Fatalf("matches = %+v", failed.Matches)
	}
	job := failed.Jobs[0]
	if job.Kind != "forward.sink" || job.Attempt != 2 || job.MaxAttempts != 2 || job.OriginalMaxAttempts != 2 {
		t.Fatalf("exhausted job = %+v, want attempt 2 / max 2 / original 2", job)
	}
	assertAttempt(t, job.Attempts[0], 1, http.StatusBadGateway, "nope", true)
	assertAttempt(t, job.Attempts[1], 2, http.StatusBadGateway, "nope", true)
	assertForwardedBodies(t, seen, 2, body)
	if hits.Load() != 2 {
		t.Fatalf("hits after exhaustion = %d, want 2", hits.Load())
	}

	retry, err := http.NewRequest(http.MethodPost, fmt.Sprintf("%s/api/jobs/%d/retry", base, job.ID), nil)
	if err != nil {
		t.Fatal(err)
	}
	retry.Header.Set(csrfRequestHeader, "1")
	resp, err := http.DefaultClient.Do(retry)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST retry: %d %s", resp.StatusCode, b)
	}
	var retried jobListItemJSON
	if err := json.Unmarshal(b, &retried); err != nil {
		t.Fatal(err)
	}
	if retried.ID != job.ID || retried.State != store.JobStatePending {
		t.Fatalf("retry body = %+v, want pending job %d", retried, job.ID)
	}
	// ADR 0002: max_attempts becomes attempt + original_max_attempts (2+2).
	if retried.Attempt != 2 || retried.MaxAttempts != 4 || retried.OriginalMaxAttempts != 2 {
		t.Fatalf("retry budget = attempt %d max %d original %d, want 2, 4 and 2",
			retried.Attempt, retried.MaxAttempts, retried.OriginalMaxAttempts)
	}

	// Client.Retry wakes the claim loop, so the third attempt should start
	// promptly. Keep the 20s deadline for the same Pi-runner lag as above.
	done := waitTimeline(t, base, ack.EventID, 20*time.Second, func(tl timelineResponseJSON) bool {
		return len(tl.Jobs) == 1 && tl.Jobs[0].State == store.JobStateCompleted && len(tl.Jobs[0].Attempts) == 3
	})
	job = done.Jobs[0]
	if job.ID != retried.ID || job.Attempt != 3 || job.MaxAttempts != 4 {
		t.Fatalf("completed job = %+v, want id %d attempt 3 / max 4", job, retried.ID)
	}
	assertAttempt(t, job.Attempts[0], 1, http.StatusBadGateway, "nope", true)
	assertAttempt(t, job.Attempts[1], 2, http.StatusBadGateway, "nope", true)
	assertAttempt(t, job.Attempts[2], 3, http.StatusOK, "ok", false)
	if got := entryKinds(done); fmt.Sprint(got) != fmt.Sprint(append(wantKinds, postkeep.TimelineKindAttempt)) {
		t.Fatalf("kinds after manual retry = %v", got)
	}
	assertForwardedBodies(t, seen, 1, body)
	if hits.Load() != 3 {
		t.Fatalf("hits after manual retry = %d, want 3", hits.Load())
	}

	if err := stop(); err != nil {
		t.Fatalf("graceful stop: %v", err)
	}
}

func waitTimeline(t *testing.T, base string, eventID int64, timeout time.Duration, ok func(timelineResponseJSON) bool) timelineResponseJSON {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last statusBody
	for {
		tl, sb := getTimeline(t, base, eventID)
		last = sb
		if sb.code == http.StatusOK && ok(tl) {
			return tl
		}
		if time.Now().After(deadline) {
			t.Fatalf("timeline never reached the expected state: status %d %s", last.code, last.body)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

type statusBody struct {
	code int
	body string
}

func getTimeline(t *testing.T, base string, eventID int64) (timelineResponseJSON, statusBody) {
	t.Helper()
	resp, err := http.Get(fmt.Sprintf("%s/api/events/%d/timeline", base, eventID))
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	sb := statusBody{code: resp.StatusCode, body: string(b)}
	if resp.StatusCode != http.StatusOK {
		return timelineResponseJSON{}, sb
	}
	var tl timelineResponseJSON
	if err := json.Unmarshal(b, &tl); err != nil {
		t.Fatalf("decode timeline: %v %s", err, b)
	}
	return tl, sb
}

func assertAttempt(t *testing.T, a timelineAttemptJSON, number, status int, output string, wantErr bool) {
	t.Helper()
	if a.Number != number || a.HTTPStatus == nil || *a.HTTPStatus != status || string(a.Output) != output || a.OutputOmitted || a.OutputTruncated {
		t.Fatalf("attempt %d = %+v (status=%v output=%q), want status %d output %q",
			number, a, a.HTTPStatus, a.Output, status, output)
	}
	if wantErr && a.Error == "" {
		t.Fatalf("attempt %d has empty error: %+v", number, a)
	}
	if !wantErr && a.Error != "" {
		t.Fatalf("attempt %d has unexpected error %q: %+v", number, a.Error, a)
	}
}

func assertForwardedBodies(t *testing.T, seen <-chan string, n int, want string) {
	t.Helper()
	for i := 0; i < n; i++ {
		select {
		case got := <-seen:
			if got != want {
				t.Fatalf("forwarded body %d = %q, want %q", i+1, got, want)
			}
		case <-time.After(time.Second):
			t.Fatalf("timed out waiting for forwarded body %d of %d", i+1, n)
		}
	}
}
