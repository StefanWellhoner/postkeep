import type { z } from "zod";
import {
  bulkReplayResultSchema,
  countsSchema,
  deadLettersListSchema,
  eventTimelineSchema,
  eventsListSchema,
  jobItemSchema,
  jobsListSchema,
  queueSchema,
  queuesListSchema,
  requeueResultSchema,
  type BulkReplayResult,
  type Counts,
  type DeadLettersList,
  type DisplayState,
  type EventTimeline,
  type EventsList,
  type JobItem,
  type JobsList,
  type Queue,
  type QueuesList,
  type RequeueResult,
} from "./schemas";

export const csrfRequestHeader = "X-Postkeep-Request";
export const csrfRequestValue = "1";

const mutatingMethods = new Set(["POST", "PUT", "PATCH", "DELETE"]);

export class APIError extends Error {
  readonly status: number;
  readonly path: string;

  constructor(status: number, message: string, path: string) {
    super(message);
    this.name = "APIError";
    this.status = status;
    this.path = path;
  }
}

export class APIValidationError extends Error {
  readonly path: string;

  constructor(path: string) {
    super(`Invalid response from ${path}`);
    this.name = "APIValidationError";
    this.path = path;
  }
}

async function readErrorMessage(response: Response): Promise<string> {
  try {
    const body: unknown = await response.json();
    if (
      typeof body === "object" &&
      body !== null &&
      "error" in body &&
      typeof body.error === "string" &&
      body.error.length > 0
    ) {
      return body.error;
    }
  } catch {
    // Fall back to the status text when the body is not JSON.
  }
  return response.statusText || `Request failed (${response.status})`;
}

function isMutatingRequest(init?: RequestInit): boolean {
  return mutatingMethods.has((init?.method ?? "GET").toUpperCase());
}

export function requestHeaders(init?: RequestInit): Headers {
  const headers = new Headers();
  headers.set("Accept", "application/json");
  new Headers(init?.headers).forEach((value, key) => {
    headers.set(key, value);
  });
  if (isMutatingRequest(init)) {
    // Set last so a caller-supplied header cannot drop or overwrite it.
    headers.set(csrfRequestHeader, csrfRequestValue);
  }
  return headers;
}

async function request(path: string, init?: RequestInit): Promise<unknown> {
  const response = await fetch(path, {
    // Revalidate GETs with If-None-Match so an unchanged poll is a 304 and
    // the browser serves its cached body (PK-44).
    ...(isMutatingRequest(init) ? {} : { cache: "no-cache" as const }),
    ...init,
    headers: requestHeaders(init),
  });
  if (!response.ok) {
    throw new APIError(response.status, await readErrorMessage(response), path);
  }
  if (response.status === 204) {
    return null;
  }
  return response.json();
}

function parse<T>(schema: z.ZodType<T>, data: unknown, path: string): T {
  const result = schema.safeParse(data);
  if (!result.success) {
    throw new APIValidationError(path);
  }
  return result.data;
}

export const defaultListLimit = 20;

export const receivedPresets = ["1h", "24h", "7d"] as const;
export type ReceivedPreset = (typeof receivedPresets)[number];

export type EventsQuery = {
  limit?: number;
  before?: string;
  input?: string;
  received?: ReceivedPreset;
  hasFailedJobs?: boolean;
};

const receivedMs: Record<ReceivedPreset, number> = {
  "1h": 60 * 60 * 1000,
  "24h": 24 * 60 * 60 * 1000,
  "7d": 7 * 24 * 60 * 60 * 1000,
};

export function receivedAfterISO(
  preset: ReceivedPreset,
  now = Date.now(),
): string {
  return new Date(now - receivedMs[preset]).toISOString();
}

export type JobsQuery = {
  limit?: number;
  before?: string;
  displayState?: DisplayState;
  queue?: string;
  kind?: string;
};

export type DeadLettersQuery = {
  limit?: number;
  before?: string;
  queue?: string;
  kind?: string;
};

export type QueuesQuery = {
  limit?: number;
  after?: string;
};

function withParams(
  path: string,
  params: Record<string, string | undefined>,
): string {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== "") {
      search.set(key, value);
    }
  }
  const query = search.toString();
  return query ? `${path}?${query}` : path;
}

export async function fetchEvents(
  query: EventsQuery = {},
): Promise<EventsList> {
  const path = withParams("/api/events", {
    limit: String(query.limit ?? defaultListLimit),
    before: query.before,
    input: query.input,
    received_after: query.received
      ? receivedAfterISO(query.received)
      : undefined,
    has_failed_jobs: query.hasFailedJobs ? "true" : undefined,
  });
  return parse(eventsListSchema, await request(path), path);
}

export async function fetchJobs(query: JobsQuery = {}): Promise<JobsList> {
  const path = withParams("/api/jobs", {
    limit: String(query.limit ?? defaultListLimit),
    before: query.before,
    display_state: query.displayState,
    queue: query.queue,
    kind: query.kind,
  });
  return parse(jobsListSchema, await request(path), path);
}

export async function fetchDeadLetters(
  query: DeadLettersQuery = {},
): Promise<DeadLettersList> {
  const path = withParams("/api/dead-letters", {
    limit: String(query.limit ?? defaultListLimit),
    before: query.before,
    queue: query.queue,
    kind: query.kind,
  });
  return parse(deadLettersListSchema, await request(path), path);
}

/** Server cap on ids per re-queue request. */
export const maxRequeueIds = 1000;

export async function requeueDeadLetters(
  ids: readonly number[],
): Promise<RequeueResult> {
  const path = "/api/dead-letters/requeue";
  const result = await request(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ ids }),
  });
  return parse(requeueResultSchema, result, path);
}

/** Filters for a bulk replay, in GET /api/events terms. Times are ISO
 * instants fixed when the dialog opens, so the dry run and the confirmed
 * run cover the same window. */
export type BulkReplayFilter = {
  input?: string;
  receivedAfter?: string;
  receivedBefore?: string;
  hasFailedJobs?: boolean;
};

export async function bulkReplay(
  filter: BulkReplayFilter,
  dryRun: boolean,
): Promise<BulkReplayResult> {
  const path = "/api/events/replay";
  const result = await request(path, {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({
      input: filter.input || undefined,
      received_after: filter.receivedAfter,
      received_before: filter.receivedBefore,
      has_failed_jobs: filter.hasFailedJobs || undefined,
      dry_run: dryRun,
    }),
  });
  return parse(bulkReplayResultSchema, result, path);
}

export async function fetchQueues(
  query: QueuesQuery = {},
): Promise<QueuesList> {
  const path = withParams("/api/queues", {
    limit: String(query.limit ?? defaultListLimit),
    after: query.after,
  });
  return parse(queuesListSchema, await request(path), path);
}

export async function fetchCounts(): Promise<Counts> {
  const path = "/api/counts";
  return parse(countsSchema, await request(path), path);
}

export async function pauseQueue(name: string): Promise<Queue> {
  const path = `/api/queues/${encodeURIComponent(name)}/pause`;
  return parse(queueSchema, await request(path, { method: "POST" }), path);
}

export async function resumeQueue(name: string): Promise<Queue> {
  const path = `/api/queues/${encodeURIComponent(name)}/resume`;
  return parse(queueSchema, await request(path, { method: "POST" }), path);
}

export async function fetchEventTimeline(id: number): Promise<EventTimeline> {
  const path = `/api/events/${id}/timeline`;
  return parse(eventTimelineSchema, await request(path), path);
}

export async function retryJob(id: number): Promise<JobItem> {
  const path = `/api/jobs/${encodeURIComponent(String(id))}/retry`;
  return parse(jobItemSchema, await request(path, { method: "POST" }), path);
}

export async function replayEvent(id: number): Promise<JobsList> {
  const path = `/api/events/${encodeURIComponent(String(id))}/replay`;
  return parse(jobsListSchema, await request(path, { method: "POST" }), path);
}
