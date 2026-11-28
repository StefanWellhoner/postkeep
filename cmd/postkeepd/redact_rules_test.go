package main

import (
	"encoding/json"
	"maps"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"

	"gitea.wellhoner.com/stefan.wellhoner/postkeep"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/internal/redact"
	"gitea.wellhoner.com/stefan.wellhoner/postkeep/store"
)

func TestEncodeTimelineRuleRedactsHeaders(t *testing.T) {
	const leak = "pk74-rule-secret"
	tests := []struct {
		name string
		rd   *redact.Redactor
		in   map[string]string
		want map[string]string
	}{
		{
			name: "nil headers stay nil",
			in:   nil,
			want: nil,
		},
		{
			name: "non-secret match headers are untouched",
			in:   map[string]string{"x-github-event": "push", ":method": "POST"},
			want: map[string]string{"x-github-event": "push", ":method": "POST"},
		},
		{
			name: "every default header in a rule is redacted, any case",
			in: map[string]string{
				"authorization": leak, "Proxy-Authorization": leak, "COOKIE": leak,
				"postkeep-signature": leak, "Set-Cookie": leak, "x-api-key": leak,
				"X-Gitlab-Token": leak, "STRIPE-SIGNATURE": leak, "x-github-event": "push",
			},
			want: map[string]string{
				"authorization": redact.HeaderValue, "Proxy-Authorization": redact.HeaderValue, "COOKIE": redact.HeaderValue,
				"postkeep-signature": redact.HeaderValue, "Set-Cookie": redact.HeaderValue, "x-api-key": redact.HeaderValue,
				"X-Gitlab-Token": redact.HeaderValue, "STRIPE-SIGNATURE": redact.HeaderValue, "x-github-event": "push",
			},
		},
		{
			name: "hub signature in a rule keeps the algorithm prefix",
			in:   map[string]string{"x-hub-signature-256": "sha256=" + leak},
			want: map[string]string{"x-hub-signature-256": "sha256=****"},
		},
		{
			name: "configured header in a rule is redacted",
			rd:   redact.New(redact.WithHeaders("X-Internal-Token")),
			in:   map[string]string{"x-internal-token": leak, "x-github-event": "push"},
			want: map[string]string{"x-internal-token": redact.HeaderValue, "x-github-event": "push"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rule := postkeep.Rule{Source: "webhook", Headers: tt.in, Kind: "k"}
			orig := maps.Clone(tt.in)
			got := encodeTimelineRule(tt.rd, rule)
			if !maps.Equal(got.Headers, tt.want) || (tt.want == nil) != (got.Headers == nil) {
				t.Fatalf("Headers = %#v, want %#v", got.Headers, tt.want)
			}
			if !maps.Equal(rule.Headers, orig) {
				t.Fatalf("rule mutated: %#v, was %#v", rule.Headers, orig)
			}
			raw, err := json.Marshal(got)
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(raw), leak) {
				t.Fatalf("secret leaked in rule JSON: %s", raw)
			}
		})
	}
}

// TestTimelineAndListRedactEverySecretSurface drives the HTTP handlers and
// checks every response surface that carries headers: the timeline event,
// the arrival entry, the matches array, the match entry, and the event list.
func TestTimelineAndListRedactEverySecretSurface(t *testing.T) {
	const leak = "pk74-surface-secret"
	tests := []struct {
		name   string
		rd     *redact.Redactor
		extra  string // extra header configured through WithHeaders, if any
		redact []string
	}{
		{
			name:   "defaults only (nil redactor)",
			redact: []string{"Set-Cookie", "x-api-key", "X-GITLAB-TOKEN", "Stripe-Signature", "authorization"},
		},
		{
			name:   "defaults and a configured header",
			rd:     redact.New(redact.WithHeaders("X-Internal-Token")),
			extra:  "x-internal-token",
			redact: []string{"Set-Cookie", "x-api-key", "X-GITLAB-TOKEN", "Stripe-Signature", "authorization"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hdrs := map[string]string{"X-GitHub-Event": "push"}
			for _, h := range tt.redact {
				hdrs[h] = leak + "-" + strings.ToLower(h)
			}
			if tt.extra != "" {
				hdrs[tt.extra] = leak + "-extra"
			}
			rule := postkeep.Rule{Source: "webhook", Kind: "k", Headers: maps.Clone(hdrs)}
			ev := store.Event{ID: 7, CreatedAt: time.Unix(1_700_000_000, 0).UTC(), Source: "webhook", Endpoint: "github", Headers: hdrs}
			tl := postkeep.Timeline{
				Event:   ev,
				Matches: []postkeep.Rule{rule},
				Entries: []postkeep.TimelineEntry{
					{Kind: postkeep.TimelineKindArrival, At: ev.CreatedAt, Event: &ev},
					{Kind: postkeep.TimelineKindMatch, At: ev.CreatedAt, Match: &postkeep.TimelineMatch{Rule: rule, JobID: 1}},
				},
			}
			h := muxTimeline(timelineHandler{load: stubTimeline{tl: tl}, redact: tt.rd})
			rr := doTimeline(h, http.MethodGet, "/api/events/7/timeline")
			if rr.Code != http.StatusOK {
				t.Fatalf("status = %d: %s", rr.Code, rr.Body.Bytes())
			}
			if strings.Contains(rr.Body.String(), leak) {
				t.Fatalf("secret leaked in timeline JSON:\n%s", rr.Body.String())
			}
			got := decodeTimeline(t, rr)
			surfaces := map[string]map[string]string{
				"event":         got.Event.Headers,
				"arrival entry": got.Entries[0].Event.Headers,
				"matches":       got.Matches[0].Headers,
				"match entry":   got.Entries[1].Match.Rule.Headers,
			}
			for name, s := range surfaces {
				for h := range hdrs {
					want := redact.HeaderValue
					if h == "X-GitHub-Event" {
						want = "push"
					}
					if s[h] != want {
						t.Errorf("%s: %s = %q, want %q", name, h, s[h], want)
					}
				}
			}

			// The event list shares the redactor.
			s := openTestDB(t)
			if _, err := s.InsertEvent(t.Context(), store.NewEvent{
				Source: "webhook", Endpoint: "github", Headers: maps.Clone(hdrs), Body: []byte("{}"), CreatedAt: ev.CreatedAt,
			}); err != nil {
				t.Fatal(err)
			}
			mux := http.NewServeMux()
			apiHandler{store: s, log: zerolog.Nop(), redact: tt.rd}.register(mux)
			lr := doAPI(mux, http.MethodGet, "/api/events")
			if lr.Code != http.StatusOK {
				t.Fatalf("list status = %d: %s", lr.Code, lr.Body.Bytes())
			}
			if strings.Contains(lr.Body.String(), leak) {
				t.Fatalf("secret leaked in list JSON:\n%s", lr.Body.String())
			}
			var list eventsListJSON
			if err := json.Unmarshal(lr.Body.Bytes(), &list); err != nil || len(list.Events) != 1 {
				t.Fatalf("decode list: %v %s", err, lr.Body.Bytes())
			}
			for h := range hdrs {
				want := redact.HeaderValue
				if h == "X-GitHub-Event" {
					want = "push"
				}
				if got := list.Events[0].Headers[h]; got != want {
					t.Errorf("list: %s = %q, want %q", h, got, want)
				}
			}
		})
	}
}
