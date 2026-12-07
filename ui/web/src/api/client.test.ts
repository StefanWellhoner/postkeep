import { afterEach, describe, expect, it, vi } from "vitest";
import {
  APIError,
  APIValidationError,
  csrfRequestHeader,
  csrfRequestValue,
  fetchCounts,
  fetchDeadLetters,
  fetchEventTimeline,
  fetchEvents,
  pauseQueue,
  replayEvent,
  requestHeaders,
  requeueDeadLetters,
  resumeQueue,
  retryJob,
} from "./client";
import { countNewerEvents } from "./query";
import {
  eventFixture,
  isoNow,
  deadLetterFixture,
  jobFixture,
  retriedPendingJobItem,
  timelineFixture,
} from "../test/fixtures";
import { jsonResponse } from "../test/render";

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("API client", () => {
  it("parses a valid counts payload", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        jsonResponse({
          events: 2,
          events_24h: 1,
          jobs: {
            scheduled: 0,
            available: 0,
            running: 0,
            retrying: 0,
            completed: 0,
            failed: 0,
            cancelled: 0,
            total: 0,
          },
          queues: 0,
          queues_paused: 0,
          webhook_endpoints: 1,
          routing_rules: 0,
          http_targets: 0,
        }),
      ),
    );
    await expect(fetchCounts()).resolves.toMatchObject({
      events: 2,
      events_24h: 1,
    });
  });

  it("raises APIError with the server message", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse({ error: "invalid before" }, 400)),
    );
    await expect(fetchEvents()).rejects.toMatchObject({
      name: "APIError",
      status: 400,
      message: "invalid before",
    } satisfies Partial<APIError>);
  });

  it("rejects a payload that does not match the schema", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse({ events: "nope" })),
    );
    await expect(fetchEvents()).rejects.toBeInstanceOf(APIValidationError);
  });

  it("parses list items with method and path and does not require headers", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        jsonResponse({
          events: [
            {
              id: 21,
              created_at: "2026-11-11T12:02:11.204Z",
              source: "webhook",
              endpoint: "github",
              method: "POST",
              path: "/in/github",
              job_count: 1,
              outcome: "jobs_pending",
            },
          ],
          total: 1,
        }),
      ),
    );
    const list = await fetchEvents();
    expect(list.events[0]).toMatchObject({
      id: 21,
      method: "POST",
      path: "/in/github",
    });
    expect(list.events[0]).not.toHaveProperty("headers");
  });

  it("rejects list items that still only have headers", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        jsonResponse({
          events: [
            {
              id: 21,
              created_at: "2026-11-11T12:02:11.204Z",
              source: "webhook",
              endpoint: "github",
              headers: { ":method": "POST", ":path": "/in/github" },
              job_count: 1,
              outcome: "jobs_pending",
            },
          ],
        }),
      ),
    );
    await expect(fetchEvents()).rejects.toBeInstanceOf(APIValidationError);
  });

  it("sends X-Postkeep-Request on pause and resume", async () => {
    const fetchMock = vi.fn<typeof fetch>(() =>
      jsonResponse({
        id: 1,
        name: "default",
        paused: true,
        created_at: isoNow,
        updated_at: isoNow,
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    await pauseQueue("default");
    await resumeQueue("default");
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/queues/default/pause");
    expect(fetchMock.mock.calls[1]?.[0]).toBe("/api/queues/default/resume");
    for (const [, init] of fetchMock.mock.calls) {
      expect(init).toMatchObject({ method: "POST" });
      expect(init?.cache).toBeUndefined();
      const headers = new Headers(init?.headers);
      expect(headers.get("Accept")).toBe("application/json");
      expect(headers.get(csrfRequestHeader)).toBe(csrfRequestValue);
    }
  });

  it("does not send X-Postkeep-Request on GET requests", async () => {
    const fetchMock = vi.fn<typeof fetch>(() =>
      jsonResponse({
        events: 0,
        events_24h: 0,
        jobs: {
          scheduled: 0,
          available: 0,
          running: 0,
          retrying: 0,
          completed: 0,
          failed: 0,
          cancelled: 0,
          total: 0,
        },
        queues: 0,
        queues_paused: 0,
        webhook_endpoints: 0,
        routing_rules: 0,
        http_targets: 0,
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    await fetchCounts();
    expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/counts");
    expect(
      new Headers(fetchMock.mock.calls[0]?.[1]?.headers).has(csrfRequestHeader),
    ).toBe(false);
  });

  it("sets X-Postkeep-Request last so caller headers cannot overwrite it", () => {
    const cases: RequestInit[] = [
      { method: "POST", headers: { [csrfRequestHeader]: "nope" } },
      {
        method: "POST",
        headers: new Headers({ [csrfRequestHeader]: "nope" }),
      },
      { method: "POST", headers: [[csrfRequestHeader, "nope"]] },
      {
        method: "PUT",
        headers: { [csrfRequestHeader]: "", Accept: "text/plain" },
      },
    ];
    for (const init of cases) {
      const headers = requestHeaders(init);
      expect(headers.get(csrfRequestHeader)).toBe(csrfRequestValue);
    }
    const overwrittenAccept = requestHeaders({
      method: "PATCH",
      headers: { [csrfRequestHeader]: "nope", Accept: "text/plain" },
    });
    expect(overwrittenAccept.get(csrfRequestHeader)).toBe(csrfRequestValue);
    expect(overwrittenAccept.get("Accept")).toBe("text/plain");
  });
});

describe("polled GETs", () => {
  it("revalidate with the HTTP cache so an unchanged poll is a 304", async () => {
    const fetchMock = vi.fn<typeof fetch>(() => jsonResponse({ events: [] }));
    vi.stubGlobal("fetch", fetchMock);
    await fetchEvents();
    expect(fetchMock.mock.calls[0]?.[1]).toMatchObject({ cache: "no-cache" });
  });
});

describe("countNewerEvents", () => {
  it("counts items ahead of the pinned head, including a full page of newer rows", () => {
    expect(
      countNewerEvents(10, [
        eventFixture(12),
        eventFixture(11),
        eventFixture(10),
      ]),
    ).toBe(2);
    expect(countNewerEvents(10, [eventFixture(13), eventFixture(12)])).toBe(2);
    expect(countNewerEvents(undefined, [eventFixture(1)])).toBe(0);
    expect(countNewerEvents(10, [])).toBe(0);
  });
});

describe("fetchEventTimeline", () => {
  it("parses a valid timeline payload", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse(timelineFixture(7))),
    );
    const timeline = await fetchEventTimeline(7);
    expect(timeline.event.id).toBe(7);
    expect(timeline.jobs).toHaveLength(1);
    expect(timeline.entries[0]?.kind).toBe("arrival");
  });

  it("rejects an invalid timeline payload", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse({ event: { id: "nope" } })),
    );
    await expect(fetchEventTimeline(1)).rejects.toBeInstanceOf(
      APIValidationError,
    );
  });
});

describe("retryJob", () => {
  it("POSTs with X-Postkeep-Request and parses the job", async () => {
    const fetchMock = vi.fn<typeof fetch>(() =>
      jsonResponse(retriedPendingJobItem()),
    );
    vi.stubGlobal("fetch", fetchMock);
    const job = await retryJob(5);
    expect(job.id).toBe(5);
    expect(job.state).toBe("pending");
    expect(job.display_state).toBe("available");
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/jobs/5/retry");
    expect(fetchMock.mock.calls[0]?.[1]).toMatchObject({ method: "POST" });
    expect(
      new Headers(fetchMock.mock.calls[0]?.[1]?.headers).get(csrfRequestHeader),
    ).toBe(csrfRequestValue);
  });

  it("raises APIError on 409", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse({ error: "job cannot be retried" }, 409)),
    );
    await expect(retryJob(5)).rejects.toMatchObject({
      name: "APIError",
      status: 409,
      message: "job cannot be retried",
    } satisfies Partial<APIError>);
  });
});

describe("replayEvent", () => {
  it("POSTs with X-Postkeep-Request and parses the new jobs", async () => {
    const fetchMock = vi.fn<typeof fetch>(() =>
      jsonResponse({ jobs: [jobFixture(9, { event_id: 21 })] }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const result = await replayEvent(21);
    expect(result.jobs.map((job) => job.id)).toEqual([9]);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock.mock.calls[0]?.[0]).toBe("/api/events/21/replay");
    expect(fetchMock.mock.calls[0]?.[1]).toMatchObject({ method: "POST" });
    expect(
      new Headers(fetchMock.mock.calls[0]?.[1]?.headers).get(csrfRequestHeader),
    ).toBe(csrfRequestValue);
  });

  it("accepts an empty job list when no rule matches", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse({ jobs: [] })),
    );
    await expect(replayEvent(21)).resolves.toEqual({ jobs: [] });
  });

  it("raises APIError on 404", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse({ error: "event not found" }, 404)),
    );
    await expect(replayEvent(21)).rejects.toMatchObject({
      name: "APIError",
      status: 404,
      message: "event not found",
    } satisfies Partial<APIError>);
  });

  it("rejects a malformed payload at the boundary", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse({ jobs: [{ id: "nope" }] })),
    );
    await expect(replayEvent(21)).rejects.toBeInstanceOf(APIValidationError);
  });
});

describe("fetchDeadLetters", () => {
  it("parses items with failure_reason and sends the filters", async () => {
    const fetchMock = vi.fn<typeof fetch>(() =>
      jsonResponse({
        jobs: [deadLetterFixture(7, { failure_reason: "lease_expired" })],
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const result = await fetchDeadLetters({
      limit: 21,
      before: "40",
      queue: "mail",
      kind: "mail.send",
    });
    expect(result.jobs[0]?.failure_reason).toBe("lease_expired");
    expect(fetchMock.mock.calls[0]?.[0]).toBe(
      "/api/dead-letters?limit=21&before=40&queue=mail&kind=mail.send",
    );
    expect(
      new Headers(fetchMock.mock.calls[0]?.[1]?.headers).has(csrfRequestHeader),
    ).toBe(false);
  });

  it("accepts an unknown failure_reason so the list can still load", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        jsonResponse({
          jobs: [{ ...deadLetterFixture(7), failure_reason: "mystery" }],
        }),
      ),
    );
    const result = await fetchDeadLetters();
    expect(result.jobs[0]?.failure_reason).toBe("mystery");
  });

  it("rejects an item without failure_reason", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse({ jobs: [jobFixture(7)] })),
    );
    await expect(fetchDeadLetters()).rejects.toBeInstanceOf(APIValidationError);
  });

  it("raises APIError with the error string", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse({ error: "list dead letters failed" }, 500)),
    );
    await expect(fetchDeadLetters()).rejects.toMatchObject({
      name: "APIError",
      status: 500,
      message: "list dead letters failed",
    } satisfies Partial<APIError>);
  });
});

describe("requeueDeadLetters", () => {
  it("POSTs the ids as JSON with X-Postkeep-Request and parses the result", async () => {
    const fetchMock = vi.fn<typeof fetch>(() =>
      jsonResponse({
        requeued: [jobFixture(7)],
        skipped: [{ id: 9, reason: "no_longer_failed" }],
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const result = await requeueDeadLetters([7, 9]);
    expect(result.requeued.map((job) => job.id)).toEqual([7]);
    expect(result.skipped).toEqual([{ id: 9, reason: "no_longer_failed" }]);
    const [path, init] = fetchMock.mock.calls[0] ?? [];
    expect(path).toBe("/api/dead-letters/requeue");
    expect(init).toMatchObject({ method: "POST" });
    expect(JSON.parse(String(init?.body))).toEqual({ ids: [7, 9] });
    const headers = new Headers(init?.headers);
    expect(headers.get("Content-Type")).toBe("application/json");
    expect(headers.get(csrfRequestHeader)).toBe(csrfRequestValue);
  });

  it("accepts a skip reason it does not know", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        jsonResponse({
          requeued: [],
          skipped: [{ id: 9, reason: "something_new" }],
        }),
      ),
    );
    await expect(requeueDeadLetters([9])).resolves.toMatchObject({
      skipped: [{ id: 9, reason: "something_new" }],
    });
  });

  it("raises APIError on 400", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse({ error: "invalid ids" }, 400)),
    );
    await expect(requeueDeadLetters([])).rejects.toMatchObject({
      name: "APIError",
      status: 400,
      message: "invalid ids",
    } satisfies Partial<APIError>);
  });

  it("rejects a malformed result", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse({ requeued: [] })),
    );
    await expect(requeueDeadLetters([1])).rejects.toBeInstanceOf(
      APIValidationError,
    );
  });
});
