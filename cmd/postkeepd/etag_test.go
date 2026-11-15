package main

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

func TestETagMatches(t *testing.T) {
	tag := `"abc"`
	cases := []struct {
		header string
		want   bool
	}{
		{"", false},
		{`"abc"`, true},
		{`W/"abc"`, true},
		{`"x", "abc"`, true},
		{`"x",W/"abc"`, true},
		{"*", true},
		{`"abcd"`, false},
		{`abc`, false},
	}
	for _, c := range cases {
		if got := etagMatches(c.header, tag); got != c.want {
			t.Errorf("etagMatches(%q) = %v, want %v", c.header, got, c.want)
		}
	}
}

// TestAPIPolledListsAnswer304WhenUnchanged covers the PK-44 idle-poll rule:
// an unchanged list costs a 304 with no body; a change yields a new ETag.
func TestAPIPolledListsAnswer304WhenUnchanged(t *testing.T) {
	ctx := context.Background()
	s := openTestDB(t)
	now := time.Date(2026, 11, 15, 6, 0, 0, 0, time.UTC)
	h := apiMux(s, func() time.Time { return now }, zerolog.Nop(), apiExtras{})
	for _, path := range []string{"/api/events?limit=20", "/api/jobs?limit=20", "/api/queues?limit=20", "/api/counts"} {
		t.Run(path, func(t *testing.T) {
			first := doAPI(h, http.MethodGet, path)
			if first.Code != http.StatusOK {
				t.Fatalf("status = %d, want 200: %s", first.Code, first.Body)
			}
			tag := first.Header().Get("ETag")
			if !strings.HasPrefix(tag, `"`) || len(tag) < 10 {
				t.Fatalf("ETag = %q, want a strong quoted tag", tag)
			}
			if cc := first.Header().Get("Cache-Control"); cc != pollCacheControl {
				t.Fatalf("Cache-Control = %q, want %q", cc, pollCacheControl)
			}
			if first.Header().Get("Access-Control-Allow-Origin") != "" {
				t.Fatal("unexpected CORS header")
			}
			again := doAPIHeader(h, http.MethodGet, path, http.Header{"If-None-Match": {tag}})
			if again.Code != http.StatusNotModified {
				t.Fatalf("status = %d, want 304", again.Code)
			}
			if again.Body.Len() != 0 {
				t.Fatalf("304 body = %q, want empty", again.Body)
			}
			if again.Header().Get("ETag") != tag {
				t.Fatalf("304 ETag = %q, want %q", again.Header().Get("ETag"), tag)
			}
			stale := doAPIHeader(h, http.MethodGet, path, http.Header{"If-None-Match": {`"stale"`}})
			if stale.Code != http.StatusOK || stale.Body.Len() == 0 {
				t.Fatalf("mismatched If-None-Match: status %d, body %d bytes", stale.Code, stale.Body.Len())
			}
		})
	}

	before := doAPI(h, http.MethodGet, "/api/events?limit=20").Header().Get("ETag")
	if _, err := s.InsertEvent(ctx, store.NewEvent{Source: "webhook", Endpoint: "gh", Body: []byte(`{}`), CreatedAt: now}); err != nil {
		t.Fatal(err)
	}
	after := doAPIHeader(h, http.MethodGet, "/api/events?limit=20", http.Header{"If-None-Match": {before}})
	if after.Code != http.StatusOK {
		t.Fatalf("after insert: status = %d, want 200", after.Code)
	}
	if after.Header().Get("ETag") == before {
		t.Fatal("ETag did not change after a new event")
	}
}

func TestAPIErrorsAreNotCached(t *testing.T) {
	h := apiMux(stubAPIError{err: errAPIStoreNil}, nil, zerolog.Nop(), apiExtras{})
	rr := doAPIHeader(h, http.MethodGet, "/api/events", http.Header{"If-None-Match": {"*"}})
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rr.Code)
	}
	if rr.Header().Get("ETag") != "" || rr.Header().Get("Cache-Control") != "" {
		t.Fatalf("error response carries cache headers: %v", rr.Header())
	}
	if !strings.Contains(rr.Body.String(), "list events failed") {
		t.Fatalf("body = %q", rr.Body)
	}
	bad := doAPI(h, http.MethodGet, "/api/events?limit=nope")
	if bad.Code != http.StatusBadRequest || bad.Header().Get("ETag") != "" {
		t.Fatalf("400: status %d, ETag %q", bad.Code, bad.Header().Get("ETag"))
	}
}

// TestETagConcurrentPolls is the race test: many pollers hit a handler whose
// body changes underneath them. Each response must be self-consistent (a 200
// whose ETag hashes its own body, or a 304 for the tag the poller sent), and
// the recorder must share no state between requests. Run with -race.
func TestETagConcurrentPolls(t *testing.T) {
	var version atomic.Int64
	h := withETag(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]int64{"v": version.Load()})
	}))
	const pollers, polls = 16, 50
	var wg sync.WaitGroup
	errc := make(chan string, pollers*polls)
	for p := 0; p < pollers; p++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var tag string
			for i := 0; i < polls; i++ {
				if i%10 == 0 {
					version.Add(1)
				}
				hdr := http.Header{}
				if tag != "" {
					hdr.Set("If-None-Match", tag)
				}
				rr := doAPIHeader(h, http.MethodGet, "/api/events", hdr)
				switch rr.Code {
				case http.StatusOK:
					got := rr.Header().Get("ETag")
					if got != bodyETag(rr.Body.Bytes()) {
						errc <- "200 ETag does not match its body"
					}
					tag = got
				case http.StatusNotModified:
					if rr.Header().Get("ETag") != tag || rr.Body.Len() != 0 {
						errc <- "304 with wrong tag or a body"
					}
				default:
					errc <- "unexpected status " + strconv.Itoa(rr.Code)
				}
			}
		}()
	}
	wg.Wait()
	close(errc)
	for msg := range errc {
		t.Error(msg)
	}
}
