import { describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import EventsPage from "./EventsPage";
import { eventFixture } from "../../test/fixtures";
import { jsonResponse, renderWithProviders, stubApi } from "../../test/render";

describe("EventsPage", () => {
  it("renders recent events from the API", async () => {
    stubApi();
    renderWithProviders(<EventsPage />, { route: "/events" });
    expect(await screen.findByText("github")).toBeTruthy();
    expect(screen.getByText("stripe")).toBeTruthy();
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
    expect(await screen.findByText("github")).toBeTruthy();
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
});
