import type { Counts, EventItem, JobItem, QueueListItem } from "../api/schemas";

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
    scheduled_at: isoNow,
    created_at: isoNow,
    updated_at: isoNow,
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
