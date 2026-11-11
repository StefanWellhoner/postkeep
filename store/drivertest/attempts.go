package drivertest

import (
	"bytes"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

func testJobAttemptMetadata(t *testing.T, s store.Store) {
	t.Run("absent HTTP stays nil", func(t *testing.T) {
		enqueue(t, s, "generic")
		j := claimOne(t, s, "generic", "w1", time.Minute)
		must(s.CompleteJob(ctx(t), store.CompleteOpts{JobID: j.ID})).get(t)
		a := onlyAttempt(t, s, j.ID)
		wantAttemptMeta(t, a, nil, nil, false, nil)
	})

	t.Run("output without HTTP status", func(t *testing.T) {
		enqueue(t, s, "out-only")
		j := claimOne(t, s, "out-only", "w1", time.Minute)
		must(s.CompleteJob(ctx(t), store.CompleteOpts{JobID: j.ID, Output: []byte("ok")})).get(t)
		a := onlyAttempt(t, s, j.ID)
		wantAttemptMeta(t, a, nil, []byte("ok"), false, ptr(int64(2)))
	})

	t.Run("HTTP 204 empty body", func(t *testing.T) {
		enqueue(t, s, "empty")
		j := claimOne(t, s, "empty", "w1", time.Minute)
		must(s.CompleteJob(ctx(t), store.CompleteOpts{
			JobID:       j.ID,
			AttemptMeta: store.AttemptMeta{HTTPStatus: ptr(204), Output: []byte{}},
		})).get(t)
		a := onlyAttempt(t, s, j.ID)
		wantAttemptMeta(t, a, ptr(204), nil, false, ptr(int64(0)))
	})

	t.Run("HTTP status 0 stored as nil", func(t *testing.T) {
		enqueue(t, s, "zero")
		j := claimOne(t, s, "zero", "w1", time.Minute)
		must(s.CompleteJob(ctx(t), store.CompleteOpts{
			JobID:       j.ID,
			AttemptMeta: store.AttemptMeta{HTTPStatus: ptr(0), Output: []byte("x")},
		})).get(t)
		a := onlyAttempt(t, s, j.ID)
		wantAttemptMeta(t, a, nil, []byte("x"), false, ptr(int64(1)))
	})

	t.Run("failed attempt keeps output and status", func(t *testing.T) {
		enqueue(t, s, "fail-out")
		j := claimOne(t, s, "fail-out", "w1", time.Minute)
		must(s.FailJob(ctx(t), store.FailOpts{
			JobID: j.ID,
			Error: "forward: unexpected status: status 503",
			AttemptMeta: store.AttemptMeta{
				Output:     []byte("unavailable"),
				HTTPStatus: ptr(503),
			},
		})).get(t)
		a := onlyAttempt(t, s, j.ID)
		if a.Error != "forward: unexpected status: status 503" {
			t.Fatalf("error = %q", a.Error)
		}
		wantAttemptMeta(t, a, ptr(503), []byte("unavailable"), false, ptr(int64(11)))
	})
}

func testJobAttemptOutputCap(t *testing.T, s store.Store) {
	maxOut := store.MaxAttemptOutputBytes
	binary := make([]byte, maxOut+8)
	for i := range binary {
		binary[i] = byte(i)
	}
	tests := []struct {
		name      string
		in        []byte
		already   bool
		wantLen   int
		wantTrunc bool
		wantOrig  int64
	}{
		{"exact cap", bytes.Repeat([]byte("a"), maxOut), false, maxOut, false, int64(maxOut)},
		{"cap+1", bytes.Repeat([]byte("b"), maxOut+1), false, maxOut, true, int64(maxOut + 1)},
		{"binary over cap", binary, false, maxOut, true, int64(len(binary))},
		{"capture below cap", bytes.Repeat([]byte("c"), 100), true, 100, true, 100},
		{"capture above cap", bytes.Repeat([]byte("d"), maxOut+50), true, maxOut, true, int64(maxOut + 50)},
	}
	for _, tt := range tests {
		t.Run("complete/"+tt.name, func(t *testing.T) {
			enqueue(t, s, "cap-ok")
			j := claimOne(t, s, "cap-ok", "w1", time.Minute)
			must(s.CompleteJob(ctx(t), store.CompleteOpts{
				JobID:       j.ID,
				AttemptMeta: store.AttemptMeta{Output: tt.in, OutputTruncated: tt.already, HTTPStatus: ptr(200)},
			})).get(t)
			a := onlyAttempt(t, s, j.ID)
			wantAttemptMeta(t, a, ptr(200), tt.in[:tt.wantLen], tt.wantTrunc, ptr(tt.wantOrig))
		})
		t.Run("fail/"+tt.name, func(t *testing.T) {
			enqueue(t, s, "cap-fail")
			j := claimOne(t, s, "cap-fail", "w1", time.Minute)
			must(s.FailJob(ctx(t), store.FailOpts{
				JobID:       j.ID,
				Error:       "boom",
				AttemptMeta: store.AttemptMeta{Output: tt.in, OutputTruncated: tt.already, HTTPStatus: ptr(500)},
			})).get(t)
			a := onlyAttempt(t, s, j.ID)
			if a.Error != "boom" {
				t.Fatalf("error = %q", a.Error)
			}
			wantAttemptMeta(t, a, ptr(500), tt.in[:tt.wantLen], tt.wantTrunc, ptr(tt.wantOrig))
		})
	}
}

func testJobAttemptFinalizeRollback(t *testing.T, s store.Store) {
	enqueue(t, s, "rb")
	j := claimOne(t, s, "rb", "w1", time.Minute)
	err := s.WithTx(ctx(t), func(tx store.Store) error {
		if _, err := tx.CompleteJob(ctx(t), store.CompleteOpts{
			JobID:       j.ID,
			AttemptMeta: store.AttemptMeta{Output: []byte("secret"), HTTPStatus: ptr(200)},
		}); err != nil {
			return err
		}
		return errRollback
	})
	if err != errRollback {
		t.Fatalf("WithTx error = %v, want rollback", err)
	}
	wantState(t, must(s.GetJob(ctx(t), j.ID)).get(t), store.JobStateRunning)
	if as := must(s.ListAttempts(ctx(t), j.ID, 0)).get(t); len(as) != 0 {
		t.Fatalf("rolled-back attempts = %+v", as)
	}

	must(s.CompleteJob(ctx(t), store.CompleteOpts{
		JobID:       j.ID,
		AttemptMeta: store.AttemptMeta{Output: []byte("ok"), HTTPStatus: ptr(201)},
	})).get(t)
	a := onlyAttempt(t, s, j.ID)
	wantAttemptMeta(t, a, ptr(201), []byte("ok"), false, ptr(int64(2)))

	_, err = s.CompleteJob(ctx(t), store.CompleteOpts{JobID: j.ID, Output: []byte("again")})
	wantErr(t, err, store.ErrConflict)
	if as := must(s.ListAttempts(ctx(t), j.ID, 0)).get(t); len(as) != 1 {
		t.Fatalf("double complete left %d attempts: %+v", len(as), as)
	}
}

func onlyAttempt(t *testing.T, s store.Store, jobID int64) store.Attempt {
	t.Helper()
	as := must(s.ListAttempts(ctx(t), jobID, 0)).get(t)
	if len(as) != 1 {
		t.Fatalf("attempts = %+v, want exactly one", as)
	}
	return as[0]
}

func wantAttemptMeta(t *testing.T, a store.Attempt, status *int, out []byte, truncated bool, orig *int64) {
	t.Helper()
	if !sameBytes(a.Output, out) {
		t.Fatalf("Output len=%d %q, want len=%d %q", len(a.Output), a.Output, len(out), out)
	}
	if a.OutputTruncated != truncated {
		t.Fatalf("OutputTruncated = %v, want %v", a.OutputTruncated, truncated)
	}
	switch {
	case (a.HTTPStatus == nil) != (status == nil):
		t.Fatalf("HTTPStatus = %v, want %v", fmtPtr(a.HTTPStatus), fmtPtr(status))
	case status != nil && *a.HTTPStatus != *status:
		t.Fatalf("HTTPStatus = %d, want %d", *a.HTTPStatus, *status)
	}
	switch {
	case (a.OutputOriginalSize == nil) != (orig == nil):
		t.Fatalf("OutputOriginalSize = %v, want %v", fmtInt64(a.OutputOriginalSize), fmtInt64(orig))
	case orig != nil && *a.OutputOriginalSize != *orig:
		t.Fatalf("OutputOriginalSize = %d, want %d", *a.OutputOriginalSize, *orig)
	}
}

func fmtPtr(p *int) any {
	if p == nil {
		return nil
	}
	return *p
}

func fmtInt64(p *int64) any {
	if p == nil {
		return nil
	}
	return *p
}
