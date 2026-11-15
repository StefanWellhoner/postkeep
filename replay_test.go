package postkeep_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/forward"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// TestReplayAfterFailedHTTPTargetIsFixed covers the PK-36 Done-when: an
// event whose HTTP target failed (job exhausted its attempts) is replayed
// once the target is fixed, and the fresh job succeeds. The original job
// and its attempts stay untouched, and the replay job is recorded on the
// event's timeline after the original run.
func TestReplayAfterFailedHTTPTargetIsFixed(t *testing.T) {
	ctx := context.Background()
	db := openDB(t)
	c := newClient(t, db, postkeep.Options{})

	var fixed atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if !fixed.Load() {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, "down")
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "ok")
	}))
	t.Cleanup(srv.Close)

	f, err := forward.New(forward.Target{
		Name:                 "hooks",
		URL:                  srv.URL,
		AllowPrivateNetworks: true,
	}, zerolog.Nop())
	if err != nil {
		t.Fatal(err)
	}
	if err := forward.Register(c, f, nil); err != nil {
		t.Fatal(err)
	}
	if err := c.AddRule(postkeep.Rule{
		Name:        "to hooks",
		Source:      "webhook",
		Endpoint:    "gh",
		Kind:        f.Kind(),
		MaxAttempts: 1,
	}); err != nil {
		t.Fatal(err)
	}

	ev, jobs, err := c.Ingest(ctx, store.NewEvent{
		Source:      "webhook",
		Endpoint:    "gh",
		ContentType: "application/json",
		Body:        []byte(`{"ok":true}`),
	})
	if err != nil || len(jobs) != 1 {
		t.Fatalf("ingest: jobs %v err %v", jobs, err)
	}
	start(t, c)
	original := waitState(t, db, jobs[0].ID, store.JobStateFailed)

	fixed.Store(true)
	replayed, err := c.Replay(ctx, ev.ID)
	if err != nil || len(replayed) != 1 || replayed[0].ID == original.ID {
		t.Fatalf("replay: %+v err %v", replayed, err)
	}
	if replayed[0].EventID == nil || *replayed[0].EventID != ev.ID {
		t.Fatalf("replay job event = %v", replayed[0].EventID)
	}
	waitState(t, db, replayed[0].ID, store.JobStateCompleted)

	tl, err := c.Timeline(ctx, ev.ID, postkeep.TimelineOpts{})
	if err != nil {
		t.Fatal(err)
	}
	if len(tl.Jobs) != 2 {
		t.Fatalf("jobs = %+v", tl.Jobs)
	}
	orig, again := tl.Jobs[0], tl.Jobs[1]
	if orig.Job.ID != original.ID || orig.Job.State != store.JobStateFailed || len(orig.Attempts) != 1 {
		t.Fatalf("original after replay = %+v", orig)
	}
	if a := orig.Attempts[0]; a.HTTPStatus == nil || *a.HTTPStatus != http.StatusBadGateway {
		t.Fatalf("original attempt = %+v", a)
	}
	if again.Job.ID != replayed[0].ID || again.Job.State != store.JobStateCompleted || len(again.Attempts) != 1 {
		t.Fatalf("replay job = %+v", again)
	}
	if a := again.Attempts[0]; a.HTTPStatus == nil || *a.HTTPStatus != http.StatusOK || a.Error != "" {
		t.Fatalf("replay attempt = %+v", a)
	}
	if again.Job.CreatedAt.Before(orig.Job.CreatedAt) {
		t.Fatalf("replay job created %v before original %v", again.Job.CreatedAt, orig.Job.CreatedAt)
	}
}
