package postkeep

import (
	"bytes"
	"context"
	"sync"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

type attemptScratchKey struct{}

// attemptScratch is an invocation-local collector. The engine attaches one
// to the handler context, RecordAttempt writes to it, and runJob passes the
// snapshot into CompleteJob/FailJob. It is never a shared job-ID map and
// never writes to the store itself.
type attemptScratch struct {
	mu   sync.Mutex
	meta store.AttemptMeta
}

func withAttemptScratch(ctx context.Context) (context.Context, *attemptScratch) {
	s := &attemptScratch{}
	return context.WithValue(ctx, attemptScratchKey{}, s), s
}

// RecordAttempt attaches meta to the current engine-owned job attempt.
// The engine persists it inside the existing finalization transaction;
// this function does not write to the store and must not be used to
// complete or fail the job. It is a no-op when ctx is not a running
// engine invocation (for example a Handler called outside a Client).
// A cancelled context is fine.
func RecordAttempt(ctx context.Context, meta store.AttemptMeta) {
	s, ok := ctx.Value(attemptScratchKey{}).(*attemptScratch)
	if !ok || s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.meta = meta
	if meta.Output != nil {
		s.meta.Output = bytes.Clone(meta.Output)
	}
	if meta.HTTPStatus != nil {
		v := *meta.HTTPStatus
		s.meta.HTTPStatus = &v
	}
}

func (s *attemptScratch) snapshot() store.AttemptMeta {
	if s == nil {
		return store.AttemptMeta{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.meta
}
