package drivertest

import (
	"bytes"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

var invalidInputCases = []testCase{
	{"RejectEventIdentifyingFields", testRejectEventIdentifyingFields},
	{"RejectJobIdentifyingFields", testRejectJobIdentifyingFields},
	{"RejectQueueName", testRejectQueueName},
	{"RejectClaimWorkerID", testRejectClaimWorkerID},
	{"AcceptBinaryByteFields", testAcceptBinaryByteFields},
	{"SanitizeFailDiagnostics", testSanitizeFailDiagnostics},
}

func testRejectEventIdentifyingFields(t *testing.T, s store.Store) {
	good := store.NewEvent{Source: "webhook", Endpoint: "orders", ContentType: "application/json", DedupeKey: "d-1", Body: []byte(`{}`)}
	tests := []struct {
		name   string
		mutate func(*store.NewEvent)
	}{
		{"source NUL", func(e *store.NewEvent) { e.Source = "web\x00hook" }},
		{"source invalid UTF-8", func(e *store.NewEvent) { e.Source = "web\xffhook" }},
		{"endpoint NUL", func(e *store.NewEvent) { e.Endpoint = "ord\x00ers" }},
		{"endpoint invalid UTF-8", func(e *store.NewEvent) { e.Endpoint = "ord\xffers" }},
		{"content type NUL", func(e *store.NewEvent) { e.ContentType = "app\x00json" }},
		{"content type invalid UTF-8", func(e *store.NewEvent) { e.ContentType = "app/\xffjson" }},
		{"dedupe key NUL", func(e *store.NewEvent) { e.DedupeKey = "d\x00-1" }},
		{"dedupe key invalid UTF-8", func(e *store.NewEvent) { e.DedupeKey = "d\xff-1" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := good
			tt.mutate(&in)
			_, err := s.InsertEvent(ctx(t), in)
			wantErr(t, err, store.ErrInvalidInput)
		})
	}
	// A clean event still stores, so the cases above did not poison the store.
	if ev := must(s.InsertEvent(ctx(t), good)).get(t); ev.ID == 0 {
		t.Fatal("clean InsertEvent returned ID 0")
	}
}

func testRejectJobIdentifyingFields(t *testing.T, s store.Store) {
	must(s.EnsureQueue(ctx(t), "orders")).get(t)
	good := store.NewJob{Queue: "orders", Kind: "deliver", Args: []byte(`{}`), MaxAttempts: 3}
	tests := []struct {
		name   string
		mutate func(*store.NewJob)
	}{
		{"queue NUL", func(j *store.NewJob) { j.Queue = "ord\x00ers" }},
		{"queue invalid UTF-8", func(j *store.NewJob) { j.Queue = "ord\xffers" }},
		{"kind NUL", func(j *store.NewJob) { j.Kind = "del\x00iver" }},
		{"kind invalid UTF-8", func(j *store.NewJob) { j.Kind = "del\xffiver" }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := good
			tt.mutate(&in)
			_, err := s.EnqueueJob(ctx(t), in)
			wantErr(t, err, store.ErrInvalidInput)
		})
	}
	if j := must(s.EnqueueJob(ctx(t), good)).get(t); j.ID == 0 {
		t.Fatal("clean EnqueueJob returned ID 0")
	}
}

func testRejectQueueName(t *testing.T, s store.Store) {
	for _, tt := range []struct{ name, q string }{
		{"NUL", "ord\x00ers"},
		{"invalid UTF-8", "ord\xffers"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.EnsureQueue(ctx(t), tt.q)
			wantErr(t, err, store.ErrInvalidInput)
		})
	}
	if q := must(s.EnsureQueue(ctx(t), "orders")).get(t); q.Name != "orders" {
		t.Fatalf("queue = %+v", q)
	}
}

func testRejectClaimWorkerID(t *testing.T, s store.Store) {
	must(s.EnsureQueue(ctx(t), "orders")).get(t)
	j := must(s.EnqueueJob(ctx(t), store.NewJob{
		Queue: "orders", Kind: "deliver", Args: []byte(`{}`), MaxAttempts: 1,
	})).get(t)
	for _, tt := range []struct{ name, worker string }{
		{"NUL", "w\x00-1"},
		{"invalid UTF-8", "w\xff-1"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.ClaimJobs(ctx(t), store.ClaimOpts{
				Queue: "orders", WorkerID: tt.worker, Lease: time.Minute, Limit: 1,
			})
			wantErr(t, err, store.ErrInvalidInput)
		})
	}
	// A clean claim still works, so the cases above did not poison the store
	// or take the job.
	held := claimOne(t, s, "orders", "w1", time.Minute)
	if held.ID != j.ID {
		t.Fatalf("clean claim got %d, want %d", held.ID, j.ID)
	}
}

func testAcceptBinaryByteFields(t *testing.T, s store.Store) {
	body := []byte{0, 1, 0xff, 'x'}
	ev := must(s.InsertEvent(ctx(t), store.NewEvent{
		Source: "webhook", Endpoint: "bin", Body: body,
	})).get(t)
	got := must(s.GetEvent(ctx(t), ev.ID)).get(t)
	if !bytes.Equal(got.Body, body) {
		t.Fatalf("body = %q, want %q", got.Body, body)
	}
	must(s.EnsureQueue(ctx(t), "orders")).get(t)
	args := []byte{0, '{', 0xff}
	j := must(s.EnqueueJob(ctx(t), store.NewJob{
		Queue: "orders", Kind: "deliver", Args: args, MaxAttempts: 1,
	})).get(t)
	gotJ := must(s.GetJob(ctx(t), j.ID)).get(t)
	if !bytes.Equal(gotJ.Args, args) {
		t.Fatalf("args = %q, want %q", gotJ.Args, args)
	}
}

func testSanitizeFailDiagnostics(t *testing.T, s store.Store) {
	must(s.EnsureQueue(ctx(t), "orders")).get(t)
	j := must(s.EnqueueJob(ctx(t), store.NewJob{
		Queue: "orders", Kind: "deliver", Args: []byte(`{}`), MaxAttempts: 1,
	})).get(t)
	held := claimOne(t, s, "orders", "w1", time.Minute)
	if held.ID != j.ID {
		t.Fatalf("claimed %d, want %d", held.ID, j.ID)
	}
	msg := "boom\x00\xffdone"
	want := store.SanitizeText(msg)
	if want == msg || want == "" {
		t.Fatalf("SanitizeText did not change %q", msg)
	}
	failed := must(s.FailJob(ctx(t), heldFail(held, msg, store.AttemptMeta{}))).get(t)
	if failed.LastError != want {
		t.Fatalf("LastError = %q, want %q", failed.LastError, want)
	}
	got := must(s.GetJob(ctx(t), failed.ID)).get(t)
	if got.LastError != want {
		t.Fatalf("GetJob LastError = %q, want %q", got.LastError, want)
	}
	as := must(s.ListAttempts(ctx(t), failed.ID, 0)).get(t)
	if len(as) != 1 {
		t.Fatalf("attempts = %d, want 1", len(as))
	}
	if as[0].Error != want {
		t.Fatalf("attempt error = %q, want %q", as[0].Error, want)
	}
	// Reads after a later clean write still succeed; ListJobs must not
	// re-validate stored diagnostics.
	listed := must(s.ListJobs(ctx(t), store.ListJobsOpts{})).get(t)
	if len(listed) != 1 || listed[0].LastError != want {
		t.Fatalf("ListJobs = %+v", listed)
	}
}
