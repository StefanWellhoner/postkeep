import { afterEach, describe, expect, it, vi } from "vitest";
import {
  APIError,
  APIValidationError,
  csrfRequestHeader,
  csrfRequestValue,
  fetchCounts,
  fetchEvents,
  pauseQueue,
  resumeQueue,
} from "./client";
import { countNewerEvents } from "./query";
import { eventFixture, isoNow } from "../test/fixtures";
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

  it("sends X-Postkeep-Request on pause and resume", async () => {
    const fetchMock = vi.fn(() =>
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
    const csrfHeaders = {
      method: "POST",
      headers: expect.objectContaining({
        Accept: "application/json",
        [csrfRequestHeader]: csrfRequestValue,
      }),
    };
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(fetchMock).toHaveBeenNthCalledWith(
      1,
      "/api/queues/default/pause",
      expect.objectContaining(csrfHeaders),
    );
    expect(fetchMock).toHaveBeenNthCalledWith(
      2,
      "/api/queues/default/resume",
      expect.objectContaining(csrfHeaders),
    );
  });

  it("does not send X-Postkeep-Request on GET requests", async () => {
    const fetchMock = vi.fn(() =>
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
    expect(fetchMock).toHaveBeenCalledWith(
      "/api/counts",
      expect.objectContaining({
        headers: expect.not.objectContaining({
          [csrfRequestHeader]: expect.anything(),
        }),
      }),
    );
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
