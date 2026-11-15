import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import { Route, Routes } from "react-router";
import EventDetailPage from "./EventDetailPage";
import {
  encodeBody,
  retriedPendingJobItem,
  retriedPendingTimeline,
  timelineFixture,
} from "../../test/fixtures";
import { renderWithProviders, stubApi } from "../../test/render";

function renderDetail(route: string) {
  return renderWithProviders(
    <Routes>
      <Route path="/events/:eventId" element={<EventDetailPage />} />
    </Routes>,
    { route },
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

afterEach(() => {
  vi.unstubAllGlobals();
});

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
        .getByRole("radio", { name: "Pretty" })
        .getAttribute("aria-checked"),
    ).toBe("true");

    expect(screen.getByText("Event arrived")).toBeTruthy();
    expect(screen.getByText("1 routing rule matched")).toBeTruthy();
    expect(screen.getByText("Job created · job 5")).toBeTruthy();
    expect(screen.getByText(/Attempt 1 failed/)).toBeTruthy();
    expect(screen.getByText(/Attempt 2 failed/)).toBeTruthy();
    expect(screen.getByText("Failed · 3 of 3 attempts")).toBeTruthy();
    expect(screen.getByText("HTTP 502 from orders-svc")).toBeTruthy();
  });

  it("switches the body to raw text", async () => {
    stubApi();
    renderDetail("/events/21");
    expect(await screen.findByText(/"hello": "world"/)).toBeTruthy();
    fireEvent.click(screen.getByRole("radio", { name: "Raw" }));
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

  it("shows Replay disabled and Retry only under a failed job", async () => {
    stubApi();
    renderDetail("/events/21");
    const replay = await screen.findByRole("button", { name: "Replay event" });
    expect(replay.hasAttribute("disabled")).toBe(true);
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
    const completedAttempt = {
      ...job.attempts[0]!,
      id: 21,
      job_id: 8,
      number: 1,
      error: undefined,
      http_status: 200,
    };
    const runningAttempt = {
      ...job.attempts[0]!,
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
    expect(screen.getByText(/kept for 7 days/)).toBeTruthy();
    expect(screen.getByText("99")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Back to events" })).toBeTruthy();
    expect(screen.queryByRole("button", { name: "Replay event" })).toBeNull();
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
});
