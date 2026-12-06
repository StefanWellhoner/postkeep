import type {
  Counts,
  DeadLetterItem,
  EventItem,
  EventTimeline,
  JobItem,
  QueueListItem,
} from "../api/schemas";

export const isoNow = "2026-11-11T12:02:11.204Z";

export const countsFixture: Counts = {
  events: 8912,
  events_24h: 1284,
  jobs: {
    scheduled: 4,
    available: 38,
    running: 7,
    retrying: 5,
    completed: 8630,
    failed: 12,
    cancelled: 9,
    total: 8705,
  },
  queues: 3,
  queues_paused: 1,
  webhook_endpoints: 4,
  routing_rules: 6,
  http_targets: 2,
};

export function eventFixture(
  id: number,
  overrides: Partial<EventItem> = {},
): EventItem {
  return {
    id,
    created_at: isoNow,
    source: "webhook",
    endpoint: "github",
    headers: { ":method": "POST", ":path": `/in/github` },
    job_count: 2,
    outcome: "jobs_pending",
    ...overrides,
  };
}

export function jobFixture(
  id: number,
  overrides: Partial<JobItem> = {},
): JobItem {
  return {
    id,
    queue: "default",
    kind: "forward.http",
    state: "running",
    display_state: "running",
    event_id: 10,
    attempt: 1,
    max_attempts: 3,
    original_max_attempts: 3,
    scheduled_at: isoNow,
    created_at: isoNow,
    updated_at: isoNow,
    ...overrides,
  };
}

export function deadLetterFixture(
  id: number,
  overrides: Partial<DeadLetterItem> = {},
): DeadLetterItem {
  return {
    ...jobFixture(id, {
      state: "failed",
      display_state: "failed",
      attempt: 5,
      max_attempts: 5,
      original_max_attempts: 5,
      last_error: "HTTP 502 from orders-svc",
    }),
    failure_reason: "exhausted",
    ...overrides,
  };
}

export function queueFixture(
  id: number,
  name: string,
  overrides: Partial<QueueListItem> = {},
): QueueListItem {
  return {
    id,
    name,
    paused: false,
    depth: 12,
    running: 4,
    failed: 3,
    created_at: isoNow,
    updated_at: isoNow,
    ...overrides,
  };
}

export function encodeBody(text: string): string {
  return btoa(text);
}

export function timelineFixture(
  id = 21,
  overrides: Partial<EventTimeline> = {},
): EventTimeline {
  const created = isoNow;
  const jobCreated = "2026-11-11T12:02:11.210Z";
  const attempt1Start = "2026-11-11T12:02:11.220Z";
  const attempt1End = "2026-11-11T12:02:12.420Z";
  const attempt2Start = "2026-11-11T12:02:52.000Z";
  const attempt2End = "2026-11-11T12:03:02.000Z";
  const attempt3Start = "2026-11-11T12:03:42.708Z";
  const attempt3End = "2026-11-11T12:03:43.020Z";
  const event = {
    id,
    created_at: created,
    source: "webhook",
    endpoint: "github",
    content_type: "application/json",
    headers: {
      ":method": "POST",
      ":path": "/in/github",
      "Content-Type": "application/json",
      Authorization: "[redacted]",
      "X-Hub-Signature-256": "sha256=deadbeefcafebabe",
      "X-GitHub-Event": "push",
      "X-GitHub-Delivery": "7f1c2a9e-5b8d-11ef-9a6e-demo",
    },
    body: encodeBody('{"hello":"world","ref":"refs/heads/main"}'),
    dedupe_key: "7f1c2a9e-5b8d-11ef-9a6e-demo",
  };
  const job = {
    id: 5,
    queue: "default",
    kind: "forward.http",
    state: "failed" as const,
    event_id: id,
    attempt: 3,
    max_attempts: 3,
    original_max_attempts: 3,
    scheduled_at: jobCreated,
    last_error: "HTTP 502 from orders-svc",
    created_at: jobCreated,
    updated_at: attempt3End,
  };
  const attempts = [
    {
      id: 11,
      job_id: 5,
      number: 1,
      started_at: attempt1Start,
      finished_at: attempt1End,
      error: "HTTP 502 Bad Gateway",
      output: encodeBody("<html>502 Bad Gateway</html>"),
      http_status: 502,
      output_truncated: true,
      output_omitted: false,
    },
    {
      id: 12,
      job_id: 5,
      number: 2,
      started_at: attempt2Start,
      finished_at: attempt2End,
      error: "timeout after 10s",
      output: encodeBody(""),
      output_truncated: false,
      output_omitted: false,
    },
    {
      id: 13,
      job_id: 5,
      number: 3,
      started_at: attempt3Start,
      finished_at: attempt3End,
      error: "connection refused",
      output: encodeBody(""),
      output_truncated: false,
      output_omitted: false,
    },
  ];
  const rule = {
    name: "github-forward",
    source: "webhook",
    endpoint: "github",
    kind: "forward.http",
    queue: "default",
    max_attempts: 3,
  };
  const timeline: EventTimeline = {
    event,
    matches: [rule],
    jobs: [{ ...job, attempts }],
    entries: [
      { kind: "arrival", at: created, event },
      { kind: "match", at: jobCreated, match: { rule, job_id: 5 } },
      { kind: "job", at: jobCreated, job },
      { kind: "attempt", at: attempt1End, attempt: attempts[0] },
      { kind: "attempt", at: attempt2End, attempt: attempts[1] },
      { kind: "attempt", at: attempt3End, attempt: attempts[2] },
    ],
    truncated: false,
  };
  return { ...timeline, ...overrides };
}

export function retriedPendingJobItem() {
  return jobFixture(5, {
    state: "pending",
    display_state: "available",
    event_id: 21,
    attempt: 3,
    max_attempts: 6,
    original_max_attempts: 3,
    last_error: undefined,
  });
}

export function retriedPendingTimeline(id = 21): EventTimeline {
  const timeline = timelineFixture(id);
  const job = timeline.jobs[0];
  if (!job) {
    return timeline;
  }
  const pending = {
    ...job,
    state: "pending" as const,
    attempt: 3,
    max_attempts: 6,
    original_max_attempts: 3,
    last_error: undefined,
    updated_at: "2026-11-11T12:04:00.000Z",
  };
  return {
    ...timeline,
    jobs: [{ ...pending, attempts: job.attempts }],
    entries: timeline.entries.map((entry) =>
      entry.kind === "job" && entry.job ? { ...entry, job: pending } : entry,
    ),
  };
}

export const replayCreatedAt = "2026-11-11T12:10:00.000Z";

/** The base timeline plus one replay: job 9, created minutes after the
 * original run, succeeded on its first attempt against the fixed target. */
export function replayedTimeline(id = 21): EventTimeline {
  const timeline = timelineFixture(id);
  const rule = timeline.matches[0];
  if (!rule) {
    return timeline;
  }
  const attemptEnd = "2026-11-11T12:10:00.340Z";
  const job = {
    id: 9,
    queue: "default",
    kind: "forward.http",
    state: "completed" as const,
    event_id: id,
    attempt: 1,
    max_attempts: 3,
    original_max_attempts: 3,
    scheduled_at: replayCreatedAt,
    created_at: replayCreatedAt,
    updated_at: attemptEnd,
  };
  const attempt = {
    id: 21,
    job_id: 9,
    number: 1,
    started_at: "2026-11-11T12:10:00.020Z",
    finished_at: attemptEnd,
    output: encodeBody("ok"),
    http_status: 200,
    output_truncated: false,
    output_omitted: false,
  };
  return {
    ...timeline,
    jobs: [...timeline.jobs, { ...job, attempts: [attempt] }],
    entries: [
      ...timeline.entries,
      { kind: "match", at: replayCreatedAt, match: { rule, job_id: 9 } },
      { kind: "job", at: replayCreatedAt, job },
      { kind: "attempt", at: attemptEnd, attempt },
    ],
  };
}
