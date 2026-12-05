package sqlite_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

// TestReadsDoNotRevalidateLegacyText inserts identifying text that would be
// rejected on write, then checks GetEvent and ListEvents still return it.
func TestReadsDoNotRevalidateLegacyText(t *testing.T) {
	db, _ := newTestDB(t)
	ctx := context.Background()
	res, err := db.RawForTest().ExecContext(ctx, `
		INSERT INTO events (created_at, source, endpoint, content_type, headers, body, dedupe_key)
		VALUES (?, ?, ?, ?, '{}', ?, ?)`,
		time.Now().UTC().UnixNano(),
		"web\x00hook",
		"end\xffpoint",
		"text/\xffplain",
		[]byte("x"),
		"d\x00-1",
	)
	if err != nil {
		t.Fatalf("raw insert: %v", err)
	}
	id, err := res.LastInsertId()
	if err != nil || id == 0 {
		t.Fatalf("id: %v %d", err, id)
	}
	ev, err := db.GetEvent(ctx, id)
	if err != nil {
		t.Fatalf("GetEvent: %v", err)
	}
	if ev.Source != "web\x00hook" || ev.Endpoint != "end\xffpoint" || ev.ContentType != "text/\xffplain" || ev.DedupeKey != "d\x00-1" {
		t.Fatalf("GetEvent rewritten: %+v", ev)
	}
	listed, err := db.ListEvents(ctx, store.ListEventsOpts{Limit: 10})
	if err != nil {
		t.Fatalf("ListEvents: %v", err)
	}
	if len(listed) != 1 || listed[0].ID != id || listed[0].Source != ev.Source {
		t.Fatalf("ListEvents = %+v", listed)
	}
	if errors.Is(err, store.ErrInvalidInput) {
		t.Fatal("read path returned ErrInvalidInput")
	}
}
