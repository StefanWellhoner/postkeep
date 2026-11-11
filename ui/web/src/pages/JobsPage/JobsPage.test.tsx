import { describe, expect, it } from "vitest";
import { fireEvent, screen } from "@testing-library/react";
import JobsPage from "./JobsPage";
import { jobFixture } from "../../test/fixtures";
import { jsonResponse, renderWithProviders, stubApi } from "../../test/render";

describe("JobsPage", () => {
  it("renders jobs and filters by display state", async () => {
    const fetchMock = stubApi();
    renderWithProviders(<JobsPage />, { route: "/jobs" });
    expect(await screen.findByText("job 5")).toBeTruthy();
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
});
