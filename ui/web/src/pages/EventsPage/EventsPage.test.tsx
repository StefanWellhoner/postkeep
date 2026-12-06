import { describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import EventsPage from "./EventsPage";
import { eventFixture } from "../../test/fixtures";
import {
  jsonResponse,
  liveChip,
  renderWithProviders,
  stubApi,
} from "../../test/render";

describe("EventsPage", () => {
  it("renders recent events from the API", async () => {
    stubApi();
    renderWithProviders(<EventsPage />, { route: "/events" });
    expect(await screen.findByRole("cell", { name: "github" })).toBeTruthy();
    expect(screen.getByRole("cell", { name: "stripe" })).toBeTruthy();
    expect(screen.getByText("Jobs pending")).toBeTruthy();
    expect(screen.getByText("All succeeded")).toBeTruthy();
    expect(screen.getByText("/in/github")).toBeTruthy();
    expect(screen.getAllByText("POST").length).toBeGreaterThan(0);
    expect(screen.getByText("21")).toBeTruthy();
    expect(screen.getByRole("link", { name: "21" }).getAttribute("href")).toBe(
      "/events/21",
    );
    expect(screen.queryByText("evt_21")).toBeNull();
    expect(
      screen.getByText("8,912 events retained · kept 7 days"),
    ).toBeTruthy();
    expect(screen.queryByText(/events in the last 24 hours/)).toBeNull();
    const failedJobs = screen.getByRole("button", { name: "Has failed jobs" });
    expect(failedJobs.className).toContain("list-page__chip--add");
    expect(failedJobs.className).not.toContain("list-page__chip--active");
    expect(failedJobs.getAttribute("aria-pressed")).toBe("false");
  });

  it("shows Received Nx only on events delivered more than once", async () => {
    stubApi({
      events: {
        events: [
          eventFixture(21, { duplicate_count: 2 }),
          eventFixture(20, { duplicate_count: 0 }),
          eventFixture(19),
        ],
      },
    });
    renderWithProviders(<EventsPage />, { route: "/events" });
    expect(await screen.findByText("Received 3×")).toBeTruthy();
    expect(screen.getAllByText(/^Received [\d,]+×$/)).toHaveLength(1);
    expect(screen.getByText("Received 3 times")).toBeTruthy();
    expect(screen.queryByText("Received 1×")).toBeNull();
  });

  it("shows a new event after a refetch when the list was empty", async () => {
    const fetchMock = stubApi({ events: { events: [] } });
    const { queryClient } = renderWithProviders(<EventsPage />, {
      route: "/events",
    });
    expect(await screen.findByText("No events yet")).toBeTruthy();
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/api/events")) {
        return jsonResponse({ events: [eventFixture(30)] });
      }
      return jsonResponse({
        events: 1,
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
        webhook_endpoints: 0,
        routing_rules: 0,
        http_targets: 0,
      });
    });
    await queryClient.invalidateQueries();
    expect(await screen.findByRole("cell", { name: "github" })).toBeTruthy();
    expect(screen.queryByText("No events yet")).toBeNull();
  });

  it("pins the current page and offers a new-events pill", async () => {
    const fetchMock = stubApi({
      events: { events: [eventFixture(20), eventFixture(19)] },
    });
    const { queryClient } = renderWithProviders(<EventsPage />, {
      route: "/events",
    });
    expect(await screen.findByText("20")).toBeTruthy();
    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/api/events")) {
        return jsonResponse({
          events: [eventFixture(22), eventFixture(21), eventFixture(20)],
        });
      }
      return jsonResponse({
        events: 3,
        events_24h: 3,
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
      });
    });
    await queryClient.invalidateQueries();
    expect(
      await screen.findByRole("button", { name: "2 new events" }),
    ).toBeTruthy();
    expect(screen.queryByText("22")).toBeNull();
    expect(
      screen.getByRole("button", { name: "2 new events" }).textContent,
    ).toBe("↑2 new events");
    expect(document.querySelector(".list-page__row--new")).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "2 new events" }));
    expect(await screen.findByText("22")).toBeTruthy();
    const highlighted = document.querySelectorAll(".list-page__row--new");
    expect(highlighted).toHaveLength(1);
    expect(highlighted[0]?.textContent).toContain("22");
    expect(screen.queryByRole("button", { name: /new event/ })).toBeNull();
  });

  it("copies the sample curl command", async () => {
    stubApi({ events: { events: [] } });
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", { ...navigator, clipboard: { writeText } });
    renderWithProviders(<EventsPage />, { route: "/events" });
    expect(await screen.findByText("No events yet")).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Copy command" }));
    await waitFor(() => expect(writeText).toHaveBeenCalled());
    expect(String(writeText.mock.calls[0]?.[0])).toContain("/in/NAME");
    expect(await screen.findByRole("button", { name: "Copied" })).toBeTruthy();
  });

  it("filters the list and puts the selection in the URL", async () => {
    const fetchMock = stubApi({
      events: {
        events: [
          eventFixture(21),
          eventFixture(20, {
            endpoint: "stripe",
            outcome: "all_succeeded",
            job_count: 1,
            headers: { ":method": "POST", ":path": "/in/stripe" },
          }),
        ],
        total: 2,
        inputs: ["github", "stripe"],
      },
    });
    renderWithProviders(<EventsPage />, { route: "/events" });
    expect(await screen.findByRole("cell", { name: "stripe" })).toBeTruthy();

    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/api/events")) {
        expect(url).toContain("input=github");
        expect(url).not.toContain("has_failed_jobs=");
        return jsonResponse({
          events: [eventFixture(21)],
          total: 1,
          inputs: ["github", "stripe"],
        });
      }
      return jsonResponse({
        events: 8912,
        events_24h: 1284,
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
      });
    });

    fireEvent.change(screen.getByRole("combobox", { name: "Input" }), {
      target: { value: "github" },
    });
    expect(await screen.findByText("21")).toBeTruthy();
    await waitFor(() => {
      expect(screen.queryByRole("cell", { name: "stripe" })).toBeNull();
    });
    expect(screen.getByRole("combobox", { name: "Input" })).toHaveProperty(
      "value",
      "github",
    );
  });

  it("restores filters from the URL on reload", async () => {
    const fetchMock = stubApi({
      events: {
        events: [eventFixture(21)],
        total: 1,
        inputs: ["github", "stripe"],
      },
    });
    renderWithProviders(<EventsPage />, {
      route: "/events?input=github&received=24h&has_failed_jobs=1",
    });
    expect(await screen.findByRole("cell", { name: "github" })).toBeTruthy();
    expect(screen.getByRole("combobox", { name: "Input" })).toHaveProperty(
      "value",
      "github",
    );
    expect(screen.getByRole("combobox", { name: "Received" })).toHaveProperty(
      "value",
      "24h",
    );
    const chip = screen.getByRole("button", { name: "Has failed jobs" });
    expect(chip.getAttribute("aria-pressed")).toBe("true");
    expect(chip.className).toContain("list-page__chip--active");
    expect(screen.getByText("1 matching event · kept 7 days")).toBeTruthy();
    const eventCalls = fetchMock.mock.calls
      .map((call) => String(call[0]))
      .filter((url) => url.startsWith("/api/events"));
    expect(eventCalls.length).toBeGreaterThan(0);
    expect(eventCalls[0]).toContain("input=github");
    expect(eventCalls[0]).toContain("has_failed_jobs=true");
    expect(eventCalls[0]).toContain("received_after=");
  });

  it("shows a filtered empty state and can clear the filters", async () => {
    const fetchMock = stubApi({
      events: { events: [], total: 0, inputs: ["github"] },
    });
    renderWithProviders(<EventsPage />, {
      route: "/events?input=github",
    });
    expect(
      await screen.findByText("No events match these filters"),
    ).toBeTruthy();
    expect(screen.queryByText("No events yet")).toBeNull();

    fetchMock.mockImplementation((input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/api/events")) {
        expect(url).not.toContain("input=");
        return jsonResponse({
          events: [eventFixture(21)],
          total: 1,
          inputs: ["github"],
        });
      }
      return jsonResponse({
        events: 1,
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
        webhook_endpoints: 0,
        routing_rules: 0,
        http_targets: 0,
      });
    });
    fireEvent.click(screen.getByRole("button", { name: "Clear filters" }));
    expect(await screen.findByRole("cell", { name: "github" })).toBeTruthy();
    expect(screen.queryByText("No events match these filters")).toBeNull();
  });

  it("keeps focus on the Has failed jobs chip when it is toggled", async () => {
    stubApi();
    renderWithProviders(<EventsPage />, { route: "/events" });
    const chip = await screen.findByRole("button", { name: "Has failed jobs" });
    chip.focus();
    expect(document.activeElement).toBe(chip);
    fireEvent.click(chip);
    const on = screen.getByRole("button", { name: "Has failed jobs" });
    expect(on.getAttribute("aria-pressed")).toBe("true");
    expect(on.className).toContain("list-page__chip--active");
    expect(document.activeElement).toBe(on);
    fireEvent.click(on);
    const off = screen.getByRole("button", { name: "Has failed jobs" });
    expect(off.getAttribute("aria-pressed")).toBe("false");
    expect(off.className).toContain("list-page__chip--add");
    expect(document.activeElement).toBe(off);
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
    renderWithProviders(<EventsPage />, { route: "/events" });
    expect(await screen.findByText("Couldn't load events")).toBeTruthy();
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
    renderWithProviders(<EventsPage />, { route: "/events" });
    expect(await screen.findByText("Couldn't load events")).toBeTruthy();
    expect(liveChip().className).toContain("live-indicator--offline");

    down = false;
    screen.getByRole("button", { name: "Refresh now" }).click();
    expect(await screen.findByText("Live · 5s")).toBeTruthy();
    await waitFor(() =>
      expect(screen.queryByText("Couldn't load events")).toBeNull(),
    );
    expect(liveChip().className).toContain("live-indicator--live");
  });
});
