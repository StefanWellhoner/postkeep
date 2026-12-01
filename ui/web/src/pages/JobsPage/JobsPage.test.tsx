import { describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import JobsPage from "./JobsPage";
import { QUEUE_CATALOG_STALE_TIME_MS, queryKeys } from "../../api/query";
import { PAGE_FETCH_LIMIT, PAGE_SIZE } from "../../lib/page";
import { jobFixture } from "../../test/fixtures";
import {
  jsonResponse,
  liveChip,
  renderWithProviders,
  stubApi,
} from "../../test/render";

describe("JobsPage", () => {
  it("renders jobs and filters by display state", async () => {
    const fetchMock = stubApi();
    renderWithProviders(<JobsPage />, { route: "/jobs" });
    expect(await screen.findByText("job 5")).toBeTruthy();
    expect(screen.queryByText("job_5")).toBeNull();
    expect(screen.queryByText("State names provisional")).toBeNull();
    expect(screen.getAllByText("Running").length).toBeGreaterThan(0);
    expect(screen.getByText("HTTP 502 from orders-svc")).toBeTruthy();

    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/api/jobs")) {
        expect(url).toContain("display_state=failed");
        return jsonResponse({
          jobs: [
            jobFixture(4, {
              state: "failed",
              display_state: "failed",
              last_error: "HTTP 502 from orders-svc",
              attempt: 3,
            }),
          ],
        });
      }
      if (url.startsWith("/api/counts")) {
        return jsonResponse({
          events: 0,
          events_24h: 0,
          jobs: {
            scheduled: 0,
            available: 0,
            running: 0,
            retrying: 0,
            completed: 0,
            failed: 12,
            cancelled: 0,
            total: 12,
          },
          queues: 0,
          queues_paused: 0,
          webhook_endpoints: 0,
          routing_rules: 0,
          http_targets: 0,
        });
      }
      return jsonResponse({ queues: [] });
    });

    fireEvent.click(screen.getByRole("link", { name: /Failed/ }));
    expect(await screen.findByText("job 4")).toBeTruthy();
    expect(screen.queryByText("job 5")).toBeNull();
  });

  it("shows an empty state for a filtered view", async () => {
    stubApi({ jobs: { jobs: [] } });
    renderWithProviders(<JobsPage />, {
      route: "/jobs?display_state=scheduled",
    });
    expect(await screen.findByText("No scheduled jobs")).toBeTruthy();
  });
  it("fetches the queue catalogue once without a poll interval", async () => {
    stubApi();
    const { queryClient } = renderWithProviders(<JobsPage />, {
      route: "/jobs",
    });
    expect(await screen.findByRole("combobox", { name: "Queue" })).toBeTruthy();
    const catalog = queryClient
      .getQueryCache()
      .find({ queryKey: queryKeys.queues({ limit: 1000 }) });
    const options = catalog?.options as {
      staleTime?: number;
      refetchInterval?: number | false;
    };
    expect(options.staleTime).toBe(QUEUE_CATALOG_STALE_TIME_MS);
    expect(options.refetchInterval).toBe(false);
  });

  it("does not enable Next on a full last page", async () => {
    const jobs = Array.from({ length: PAGE_SIZE }, (_, index) =>
      jobFixture(PAGE_SIZE - index),
    );
    stubApi({ jobs: { jobs } });
    renderWithProviders(<JobsPage />, { route: "/jobs" });
    expect(await screen.findByText("job 20")).toBeTruthy();
    expect(screen.getByText("job 1")).toBeTruthy();
    expect(
      (screen.getByRole("button", { name: "Next" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
  });

  it("enables Next only when a further page exists and cursors from the last visible row", async () => {
    const jobs = Array.from({ length: PAGE_FETCH_LIMIT }, (_, index) =>
      jobFixture(PAGE_FETCH_LIMIT - index),
    );
    const fetchMock = stubApi({ jobs: { jobs } });
    renderWithProviders(<JobsPage />, { route: "/jobs" });
    expect(await screen.findByText("job 21")).toBeTruthy();
    expect(screen.getByText("job 2")).toBeTruthy();
    expect(screen.queryByText("job 1")).toBeNull();
    const next = screen.getByRole("button", { name: "Next" });
    expect((next as HTMLButtonElement).disabled).toBe(false);

    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/api/jobs")) {
        expect(url).toContain("before=2");
        expect(url).not.toContain("before=1");
        return jsonResponse({ jobs: [jobFixture(1)] });
      }
      if (url.startsWith("/api/counts")) {
        return jsonResponse({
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
            total: 1,
          },
          queues: 0,
          queues_paused: 0,
          webhook_endpoints: 0,
          routing_rules: 0,
          http_targets: 0,
        });
      }
      return jsonResponse({ queues: [] });
    });

    fireEvent.click(next);
    expect(await screen.findByText("job 1")).toBeTruthy();
    expect(screen.queryByText("job 21")).toBeNull();
    expect(
      (screen.getByRole("button", { name: "Next" }) as HTMLButtonElement)
        .disabled,
    ).toBe(true);
  });

  it("shows an error banner and the Offline chip when first load fails", async () => {
    const ok = stubApi() as (
      input: RequestInfo | URL,
      init?: RequestInit,
    ) => Promise<Response>;
    vi.stubGlobal(
      "fetch",
      vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
        if (String(input).startsWith("/api/jobs")) {
          return jsonResponse({ error: "store unavailable" }, 500);
        }
        return ok(input, init);
      }),
    );
    renderWithProviders(<JobsPage />, { route: "/jobs" });
    expect(await screen.findByText("Couldn't load jobs")).toBeTruthy();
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
        if (down && String(input).startsWith("/api/jobs")) {
          return jsonResponse({ error: "store unavailable" }, 500);
        }
        return ok(input, init);
      }),
    );
    renderWithProviders(<JobsPage />, { route: "/jobs" });
    expect(await screen.findByText("Couldn't load jobs")).toBeTruthy();
    expect(liveChip().className).toContain("live-indicator--offline");

    down = false;
    screen.getByRole("button", { name: "Refresh now" }).click();
    expect(await screen.findByText("Live · 5s")).toBeTruthy();
    await waitFor(() =>
      expect(screen.queryByText("Couldn't load jobs")).toBeNull(),
    );
    expect(liveChip().className).toContain("live-indicator--live");
  });
});
