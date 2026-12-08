import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  act,
  fireEvent,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { Route, Routes } from "react-router";
import EventDetailPage from "./EventDetailPage";
import {
  encodeBody,
  jobFixture,
  replayedTimeline,
  retriedPendingJobItem,
  retriedPendingTimeline,
  timelineFixture,
} from "../../test/fixtures";
import { QueryClient } from "@tanstack/react-query";
import {
  jsonResponse,
  liveChip,
  renderWithProviders,
  stubApi,
} from "../../test/render";

function renderDetail(route: string, queryClient?: QueryClient) {
  return renderWithProviders(
    <Routes>
      <Route path="/events/:eventId" element={<EventDetailPage />} />
    </Routes>,
    { route, queryClient },
  );
}

async function openRetryConfirm() {
  fireEvent.click(await screen.findByRole("button", { name: "Retry" }));
  expect(screen.getByText("Retry this job?")).toBeTruthy();
}

async function confirmRetry() {
  await openRetryConfirm();
  fireEvent.click(screen.getByRole("button", { name: "Retry" }));
}

/** Inside the fixture event's 7-day retention window. */
const insideRetention = Date.parse("2026-11-12T09:00:00.000Z");

beforeEach(() => {
  vi.spyOn(Date, "now").mockReturnValue(insideRetention);
});

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

function replayPosts(fetchMock: ReturnType<typeof stubApi>) {
  return fetchMock.mock.calls.filter(
    ([input, init]) =>
      String(input) === "/api/events/21/replay" &&
      (init?.method ?? "GET").toUpperCase() === "POST",
  );
}

async function openReplayConfirm() {
  fireEvent.click(await screen.findByRole("button", { name: "Replay event" }));
  return screen.getByRole("dialog", { name: "Replay this event?" });
}

describe("EventDetailPage", () => {
  it("renders event metadata, redacted headers, pretty body and timeline", async () => {
    stubApi();
    renderDetail("/events/21");

    expect(await screen.findByText("github")).toBeTruthy();
    expect(screen.getByRole("heading", { name: "21" })).toBeTruthy();
    expect(screen.getAllByText(/POST \/in\/github/).length).toBeGreaterThan(0);
    expect(
      screen.getAllByText("7f1c2a9e-5b8d-11ef-9a6e-demo").length,
    ).toBeGreaterThan(0);
    expect(screen.getByText(/7-day retention/)).toBeTruthy();

    expect(screen.getByText("Authorization")).toBeTruthy();
    expect(screen.getAllByText("****").length).toBeGreaterThan(0);
    expect(screen.getByText("sha256=****")).toBeTruthy();
    expect(screen.queryByText(/deadbeef/)).toBeNull();
    expect(screen.queryByText("[redacted]")).toBeNull();
    expect(screen.queryByText(/verified/i)).toBeNull();

    expect(screen.getByText(/"hello": "world"/)).toBeTruthy();
    expect(
      screen
        .getByRole("button", { name: "Pretty" })
        .getAttribute("aria-pressed"),
    ).toBe("true");

    expect(screen.getByText("Event arrived")).toBeTruthy();
    expect(screen.getByText("1 routing rule matched")).toBeTruthy();
    expect(screen.getByText("Job created · job 5")).toBeTruthy();
    expect(screen.getByText(/Attempt 1 failed/)).toBeTruthy();
    expect(screen.getByText(/Attempt 2 failed/)).toBeTruthy();
    expect(screen.getByText("Failed · 3 of 3 attempts")).toBeTruthy();
    expect(screen.getByText("HTTP 502 from orders-svc")).toBeTruthy();
  });

  it("shows Received Nx when the event was delivered more than once", async () => {
    const base = timelineFixture();
    stubApi({
      timeline: { ...base, event: { ...base.event, duplicate_count: 2 } },
    });
    renderDetail("/events/21");
    expect(await screen.findByText("Received 3×")).toBeTruthy();
    expect(screen.getByText("Received 3 times")).toBeTruthy();
  });

  it("shows no Received Nx for a single delivery", async () => {
    stubApi();
    renderDetail("/events/21");
    expect(await screen.findByText("github")).toBeTruthy();
    expect(screen.queryByText(/^Received [\d,]+×$/)).toBeNull();
  });

  it("switches the body to raw text", async () => {
    stubApi();
    renderDetail("/events/21");
    expect(await screen.findByText(/"hello": "world"/)).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Raw" }));
    expect(
      screen.getByText('{"hello":"world","ref":"refs/heads/main"}'),
    ).toBeTruthy();
  });

  it("copies a redacted curl command", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    stubApi();
    renderDetail("/events/21");
    expect(
      await screen.findByRole("button", { name: "Copy as curl" }),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Copy as curl" }));
    expect(writeText).toHaveBeenCalledTimes(1);
    const command = String(writeText.mock.calls[0]?.[0]);
    expect(command).toContain("curl -X POST");
    expect(command).toContain("/in/github");
    expect(command).toContain("Authorization: ****");
    expect(command).toContain("sha256=****");
    expect(command).not.toContain("deadbeef");
    expect(command).not.toContain("[redacted]");
  });

  it("enables Replay inside retention and shows Retry only under a failed job", async () => {
    stubApi();
    renderDetail("/events/21");
    const replay = await screen.findByRole("button", { name: "Replay event" });
    expect(replay.hasAttribute("disabled")).toBe(false);
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Cancel job" })).toBeNull();
  });

  it("asks for an inline confirm before calling the API", async () => {
    const fetchMock = stubApi();
    renderDetail("/events/21");
    await openRetryConfirm();
    expect(screen.getByRole("group", { name: "Retry this job?" })).toBeTruthy();
    expect(
      fetchMock.mock.calls.some(
        ([input, init]) =>
          String(input).includes("/retry") &&
          (init?.method ?? "GET").toUpperCase() === "POST",
      ),
    ).toBe(false);
    fireEvent.click(screen.getByRole("button", { name: "Keep" }));
    expect(screen.queryByText("Retry this job?")).toBeNull();
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  it("dismisses the confirm with Escape and focuses Retry", async () => {
    stubApi();
    renderDetail("/events/21");
    await openRetryConfirm();
    const group = screen.getByRole("group", { name: "Retry this job?" });
    expect(screen.getByRole("button", { name: "Retry" })).toBe(
      document.activeElement,
    );
    fireEvent.keyDown(group, { key: "Escape" });
    expect(screen.queryByText("Retry this job?")).toBeNull();
    expect(screen.getByRole("button", { name: "Retry" })).toBe(
      document.activeElement,
    );
  });

  it("does not show Retry for completed or running jobs", async () => {
    const timeline = timelineFixture();
    const job = timeline.jobs[0];
    if (!job) {
      throw new Error("expected a job in the fixture");
    }
    const completed = {
      ...job,
      id: 8,
      state: "completed" as const,
      attempt: 1,
      max_attempts: 3,
      last_error: undefined,
    };
    const running = {
      ...job,
      id: 9,
      state: "running" as const,
      attempt: 1,
      max_attempts: 3,
      last_error: undefined,
    };
    const baseAttempt = job.attempts[0];
    if (!baseAttempt) {
      throw new Error("expected an attempt in the fixture");
    }
    const completedAttempt = {
      ...baseAttempt,
      id: 21,
      job_id: 8,
      number: 1,
      error: undefined,
      http_status: 200,
    };
    const runningAttempt = {
      ...baseAttempt,
      id: 22,
      job_id: 9,
      number: 1,
      finished_at: "0001-01-01T00:00:00Z",
      error: undefined,
      http_status: undefined,
    };
    stubApi({
      timeline: {
        ...timeline,
        jobs: [
          { ...completed, attempts: [completedAttempt] },
          { ...running, attempts: [runningAttempt] },
        ],
        entries: [
          timeline.entries[0],
          {
            kind: "job",
            at: completed.created_at,
            job: completed,
          },
          {
            kind: "attempt",
            at: completedAttempt.finished_at,
            attempt: completedAttempt,
          },
          {
            kind: "job",
            at: running.created_at,
            job: running,
          },
          {
            kind: "attempt",
            at: runningAttempt.started_at,
            attempt: runningAttempt,
          },
        ],
      },
    });
    renderDetail("/events/21");
    expect(await screen.findByText("Succeeded · 1 of 3 attempts")).toBeTruthy();
    expect(screen.getByText("Attempt 1 running…")).toBeTruthy();
    expect(screen.queryByText(/Failed ·/)).toBeNull();
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  });

  it("refetches the timeline after a successful retry", async () => {
    let retried = false;
    const fetchMock = stubApi({
      timeline: () => (retried ? retriedPendingTimeline() : timelineFixture()),
      retry: retriedPendingJobItem(),
      onRetry: () => {
        retried = true;
      },
    });
    renderDetail("/events/21");
    await confirmRetry();
    await waitFor(() => {
      expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
    });
    expect(screen.getByText("Failed · 3 of 3 attempts")).toBeTruthy();
    expect(screen.getByText("Queued · manual retry")).toBeTruthy();
    expect(screen.getByText("Next attempt 4 of 6 · same target")).toBeTruthy();
    const retryCall = fetchMock.mock.calls.find(
      ([input, init]) =>
        String(input) === "/api/jobs/5/retry" &&
        (init?.method ?? "GET").toUpperCase() === "POST",
    );
    expect(retryCall).toBeTruthy();
  });

  it("shows a muted 409 warning with Refresh, without a status code", async () => {
    stubApi({
      retry: { error: "job cannot be retried" },
      retryStatus: 409,
    });
    renderDetail("/events/21");
    await confirmRetry();
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toContain(
      "This job can’t be retried. It may already have been retried, or it is no longer failed.",
    );
    expect(alert.textContent).toContain(
      "Refresh the timeline to see its current state.",
    );
    expect(alert.textContent).not.toContain("409");
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "Refresh" }));
    expect(await screen.findByRole("button", { name: "Retry" })).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
  });

  it("shows a disabled Retrying… state while the request is in flight", async () => {
    let release!: () => void;
    const retryWait = new Promise<void>((resolve) => {
      release = resolve;
    });
    stubApi({
      retry: { error: "job cannot be retried" },
      retryStatus: 409,
      retryWait,
    });
    renderDetail("/events/21");
    await confirmRetry();
    const pending = await screen.findByRole("button", { name: "Retrying…" });
    expect(pending.hasAttribute("disabled")).toBe(true);
    expect(pending.getAttribute("aria-busy")).toBe("true");
    expect(pending.className).toContain("retry-pending__button");
    expect(pending.querySelector(".retry-spinner")).toBeTruthy();
    expect(screen.queryByRole("alert")).toBeNull();
    release();
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).not.toContain("409");
    expect(screen.getByRole("button", { name: "Refresh" })).toBeTruthy();
  });

  it("shows an inline 404 error without a status code", async () => {
    stubApi({
      retry: { error: "job not found" },
      retryStatus: 404,
    });
    renderDetail("/events/21");
    await confirmRetry();
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toBe("Job not found. It may have been purged.");
    expect(alert.textContent).not.toContain("404");
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull();
  });

  it("shows the event-not-found state for a missing event", async () => {
    stubApi({
      timeline: { error: "event not found" },
      timelineStatus: 404,
    });
    renderDetail("/events/99");
    expect(
      await screen.findByRole("heading", { level: 1, name: "Event not found" }),
    ).toBeTruthy();
    expect(screen.getByText("evt_?")).toBeTruthy();
    expect(screen.getByText(/kept for 7 days/)).toBeTruthy();
    expect(screen.getByText("99")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Back to events" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Replay event" })).toBeNull();
  });

  it("does not flash an error banner on the way to not found", async () => {
    const fetchMock = stubApi({
      timeline: { error: "event not found" },
      timelineStatus: 404,
    });
    const queryClient = new QueryClient({
      defaultOptions: {
        queries: { retry: 1, retryDelay: 50, refetchOnWindowFocus: false },
      },
    });
    renderDetail("/events/99", queryClient);
    expect(
      await screen.findByRole("heading", { level: 1, name: "Event not found" }),
    ).toBeTruthy();
    expect(screen.queryByText("Couldn't load event")).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
    const timelineCalls = fetchMock.mock.calls.filter(([input]) =>
      String(input).includes("/timeline"),
    );
    expect(timelineCalls).toHaveLength(1);
  });

  it("shows not found for a non-numeric id without calling the API", async () => {
    const fetchMock = stubApi();
    fetchMock.mockClear();
    renderDetail("/events/abc");
    expect(
      await screen.findByRole("heading", { level: 1, name: "Event not found" }),
    ).toBeTruthy();
    expect(screen.getByText("abc")).toBeTruthy();
    expect(
      fetchMock.mock.calls.some(([input]) =>
        String(input).includes("/timeline"),
      ),
    ).toBe(false);
  });

  it("marks truncated and omitted attempt output", async () => {
    const timeline = timelineFixture();
    const attempt = timeline.jobs[0]?.attempts[0];
    if (attempt) {
      attempt.output = encodeBody("partial-output");
      attempt.output_truncated = true;
      attempt.output_omitted = false;
    }
    const last = timeline.jobs[0]?.attempts[2];
    if (last) {
      last.output_omitted = true;
      last.output = encodeBody("secret-should-not-show");
    }
    stubApi({ timeline });
    renderDetail("/events/21");
    expect(await screen.findByText(/partial-output/)).toBeTruthy();
    expect(screen.getByText(/\(truncated\)/)).toBeTruthy();
    expect(screen.getByText(/output omitted/)).toBeTruthy();
    expect(screen.queryByText(/secret-should-not-show/)).toBeNull();
  });

  it("shows a muted inline alert and keeps Retry when the request fails on the network", async () => {
    stubApi({ retryNetworkError: true });
    renderDetail("/events/21");
    await confirmRetry();
    const alert = await screen.findByRole("alert");
    expect(alert.textContent).toBe(
      "Couldn’t reach the API. The job was not retried.",
    );
    expect(alert.textContent).not.toMatch(/\b\d{3}\b/);
    expect(alert.className).toContain("retry-message--warning");
    expect(screen.getByRole("button", { name: "Retry" })).toBeTruthy();
  });

  describe("replay", () => {
    it("confirms before calling the API and can be cancelled", async () => {
      const fetchMock = stubApi();
      renderDetail("/events/21");
      const dialog = await openReplayConfirm();
      expect(within(dialog).getByText(/through the/).textContent).toContain(
        "Replay sends event 21 through the current routing rules",
      );
      expect(within(dialog).getByText(/Rules may have changed/)).toBeTruthy();
      expect(replayPosts(fetchMock)).toHaveLength(0);
      fireEvent.click(within(dialog).getByRole("button", { name: "Cancel" }));
      expect(
        screen.queryByRole("dialog", { name: "Replay this event?" }),
      ).toBeNull();
      expect(replayPosts(fetchMock)).toHaveLength(0);
      expect(document.activeElement).toBe(
        screen.getByRole("button", { name: "Replay event" }),
      );
    });

    it("POSTs with the CSRF header, shows pending, then a success toast", async () => {
      let release = () => {};
      const replayWait = new Promise<void>((resolve) => {
        release = resolve;
      });
      const fetchMock = stubApi({
        replay: { jobs: [jobFixture(9, { event_id: 21 })] },
        replayWait,
      });
      renderDetail("/events/21");
      const dialog = await openReplayConfirm();
      fireEvent.click(
        within(dialog).getByRole("button", { name: "Replay event" }),
      );

      const pending = await within(dialog).findByRole("button", {
        name: "Replaying…",
      });
      expect(pending.hasAttribute("disabled")).toBe(true);
      expect(pending.getAttribute("aria-busy")).toBe("true");
      // PK-41 override: full opacity and cursor wait, not the disabled fade.
      expect(pending.classList.contains("retry-pending__button")).toBe(true);
      expect(
        within(dialog)
          .getByRole("button", { name: "Close" })
          .hasAttribute("disabled"),
      ).toBe(true);
      expect(
        within(dialog)
          .getByRole("button", { name: "Cancel" })
          .hasAttribute("disabled"),
      ).toBe(true);

      const posts = replayPosts(fetchMock);
      expect(posts).toHaveLength(1);
      expect(
        new Headers(posts[0]?.[1]?.headers).get("X-Postkeep-Request"),
      ).toBe("1");

      release();
      expect(await screen.findByText("Replay started")).toBeTruthy();
      expect(
        screen.getByText(
          "1 new job created from the current routing rules. The original run is unchanged.",
        ),
      ).toBeTruthy();
      await waitFor(() =>
        expect(
          screen.queryByRole("dialog", { name: "Replay this event?" }),
        ).toBeNull(),
      );
    });

    it("says so when no routing rule matches", async () => {
      stubApi({ replay: { jobs: [] } });
      renderDetail("/events/21");
      const dialog = await openReplayConfirm();
      fireEvent.click(
        within(dialog).getByRole("button", { name: "Replay event" }),
      );
      expect(await screen.findByText("Nothing to replay")).toBeTruthy();
      expect(
        screen.getByText(
          "No routing rule matches this event now, so no jobs were created.",
        ),
      ).toBeTruthy();
    });

    it("shows a Replay failed toast for a purged event", async () => {
      stubApi({ replay: { error: "event not found" }, replayStatus: 404 });
      renderDetail("/events/21");
      const dialog = await openReplayConfirm();
      fireEvent.click(
        within(dialog).getByRole("button", { name: "Replay event" }),
      );
      const alert = await screen.findByRole("alert");
      expect(within(alert).getByText("Replay failed")).toBeTruthy();
      expect(
        within(alert).getByText("Event not found. It may have been purged."),
      ).toBeTruthy();
    });

    it("shows a Replay failed toast when the API is unreachable", async () => {
      stubApi({ replayNetworkError: true });
      renderDetail("/events/21");
      const dialog = await openReplayConfirm();
      fireEvent.click(
        within(dialog).getByRole("button", { name: "Replay event" }),
      );
      const alert = await screen.findByRole("alert");
      expect(within(alert).getByText("Replay failed")).toBeTruthy();
      expect(
        within(alert).getByText(
          "Couldn’t reach the API. The event was not replayed.",
        ),
      ).toBeTruthy();
      expect(screen.getByRole("button", { name: "Replay event" })).toBeTruthy();
    });

    it("disables Replay with an explanation outside retention", async () => {
      vi.spyOn(Date, "now").mockReturnValue(
        Date.parse("2026-11-20T00:00:00.000Z"),
      );
      stubApi();
      renderDetail("/events/21");
      const replay = await screen.findByRole("button", {
        name: "Replay event",
      });
      expect(replay.hasAttribute("disabled")).toBe(false);
      expect(replay.getAttribute("aria-disabled")).toBe("true");
      const describedBy = replay.getAttribute("aria-describedby");
      expect(describedBy).toBeTruthy();
      const note = document.getElementById(describedBy ?? "");
      expect(note?.textContent).toBe(
        "This event is outside the 7-day retention window and can’t be replayed.",
      );
      expect(note?.classList.contains("visually-hidden")).toBe(false);
      expect(
        screen.getByText(
          "This event is outside the 7-day retention window and can’t be replayed.",
        ),
      ).toBe(note);
      expect(replay.hasAttribute("title")).toBe(false);
    });

    it("POSTs once when confirm is double-clicked", async () => {
      const fetchMock = stubApi({
        replay: { jobs: [jobFixture(9, { event_id: 21 })] },
      });
      renderDetail("/events/21");
      const dialog = await openReplayConfirm();
      const confirm = within(dialog).getByRole("button", {
        name: "Replay event",
      });
      // Two native clicks before React re-renders the pending state.
      act(() => {
        confirm.click();
        confirm.click();
      });
      expect(await screen.findByText("Replay started")).toBeTruthy();
      expect(replayPosts(fetchMock)).toHaveLength(1);
    });

    it("groups replay-created jobs under a Replay #1 card", async () => {
      stubApi({ timeline: replayedTimeline() });
      renderDetail("/events/21");
      const card = await screen.findByRole("region", { name: "Replay #1" });
      expect(within(card).getByText("Job created · job 9")).toBeTruthy();
      expect(within(card).getByText(/Attempt 1 succeeded/)).toBeTruthy();
      expect(
        within(card).getByText("Succeeded · 1 of 3 attempts"),
      ).toBeTruthy();
      expect(
        within(card).getByText(/1 job created · evaluated with current rules/),
      ).toBeTruthy();
      expect(within(card).queryByText("Job created · job 5")).toBeNull();
      expect(screen.getByText("Job created · job 5")).toBeTruthy();
      expect(screen.getByText("Failed · 3 of 3 attempts")).toBeTruthy();
    });
  });

  it("shows an error banner and the Offline chip when first load fails", async () => {
    const ok = stubApi() as (
      input: RequestInfo | URL,
      init?: RequestInit,
    ) => Promise<Response>;
    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        if (String(input).startsWith("/api/events")) {
          return jsonResponse({ error: "store unavailable" }, 500);
        }
        return ok(input, init);
      }),
    );
    renderDetail("/events/21");
    expect(await screen.findByText("Couldn't load event")).toBeTruthy();
    expect(liveChip().className).toContain("live-indicator--offline");
    expect(liveChip().textContent).toContain("Offline");
    expect(screen.queryByText("Live · 5s")).toBeNull();
    expect(screen.getByRole("button", { name: "Refresh now" })).toBeTruthy();
  });

  it("clears the banner and returns the chip to Live after a later poll succeeds", async () => {
    let down = true;
    const ok = stubApi() as (
      input: RequestInfo | URL,
      init?: RequestInit,
    ) => Promise<Response>;
    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        if (down && String(input).startsWith("/api/events")) {
          return jsonResponse({ error: "store unavailable" }, 500);
        }
        return ok(input, init);
      }),
    );
    renderDetail("/events/21");
    expect(await screen.findByText("Couldn't load event")).toBeTruthy();
    expect(liveChip().className).toContain("live-indicator--offline");

    down = false;
    screen.getByRole("button", { name: "Refresh now" }).click();
    expect(await screen.findByText("Live · 5s")).toBeTruthy();
    await waitFor(() =>
      expect(screen.queryByText("Couldn't load event")).toBeNull(),
    );
    expect(liveChip().className).toContain("live-indicator--live");
  });
});
