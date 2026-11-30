import { describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import App from "../../App";
import OverviewPage from "./OverviewPage";
import NotFoundPage from "../NotFoundPage";
import { jsonResponse, renderWithProviders, stubApi } from "../../test/render";

function liveChip(): HTMLElement {
  const el = document.querySelector<HTMLElement>(".live-indicator");
  if (!el) {
    throw new Error("no live indicator");
  }
  return el;
}

describe("Overview and 404 polish", () => {
  it("shows live stat values, sub-lines and View links", async () => {
    stubApi();
    renderWithProviders(<OverviewPage />);
    expect(await screen.findByText("1,284")).toBeTruthy();
    expect(screen.getByText("8,912 in last 7 days")).toBeTruthy();
    expect(screen.getByText("Waiting for manual retry")).toBeTruthy();
    const failedStat = screen.getByText("Failed jobs").closest(".stats-card");
    expect(
      failedStat?.querySelector(".stats-card__value--danger"),
    ).toBeTruthy();
    expect(failedStat?.querySelector(".stats-card__value")?.textContent).toBe(
      "12",
    );
    const failedState = screen.getByRole("link", { name: /Failed/ });
    expect(
      failedState.querySelector(".overview-page__state-count--danger"),
    ).toBeTruthy();
    expect(screen.queryByText("Provisional")).toBeNull();
    expect(screen.getByText("38 waiting · 4 scheduled")).toBeTruthy();
    expect(screen.getByText("1 paused")).toBeTruthy();
    expect(screen.getAllByRole("link", { name: "View →" })).toHaveLength(4);
    expect(screen.getByRole("link", { name: "View all jobs →" })).toBeTruthy();
    expect(screen.getByText("8,630")).toBeTruthy();
  });

  it("shows the requested path on the not-found page", async () => {
    stubApi();
    renderWithProviders(<NotFoundPage />, { route: "/missing?x=1" });
    expect(await screen.findByText("Requested")).toBeTruthy();
    expect(screen.getByText("/missing?x=1")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Go to Overview" })).toBeTruthy();
    expect(screen.getByRole("button", { name: "View events" })).toBeTruthy();
  });

  it("puts live counts on sidebar nav items", async () => {
    stubApi();
    renderWithProviders(<App />, { route: "/" });
    expect(await screen.findByText("8.9k")).toBeTruthy();
    const nav = screen.getByRole("navigation", { name: "Primary" });
    expect(nav.textContent).toContain("Events");
    expect(nav.textContent).toContain("Webhook endpoints");
    expect(nav.textContent).toContain("4");
    expect(nav.textContent).toContain("Queues");
    expect(nav.textContent).toContain("3");
    expect(nav.textContent).not.toContain("Mock data");
    expect(nav.textContent).not.toContain("Not connected");
    expect(nav.textContent).not.toMatch(
      /pi-5\.local|v\d+\.\d+|build [0-9a-f]{7}/,
    );
    expect(await screen.findByText("Live · 5s")).toBeTruthy();
  });

  it("shows an error banner and the Offline chip when first load fails", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse({ error: "store unavailable" }, 500)),
    );
    renderWithProviders(<OverviewPage />);
    expect(await screen.findByText("Couldn't load overview data")).toBeTruthy();
    expect(screen.getByText("store unavailable")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Refresh now" })).toBeTruthy();
    expect(liveChip().className).toContain("live-indicator--offline");
    expect(liveChip().textContent).toContain("Offline");
    expect(screen.queryByText("Live · 5s")).toBeNull();
    expect(screen.getAllByText("—").length).toBeGreaterThan(0);
  });

  it("shows the stale banner and Stale chip when some queries have data", async () => {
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
    renderWithProviders(<OverviewPage />);
    expect(await screen.findByText("Can't reach the API")).toBeTruthy();
    expect(
      screen.getByText("Retrying every few seconds; lists may be stale."),
    ).toBeTruthy();
    expect(screen.queryByText("Couldn't load overview data")).toBeNull();
    expect(liveChip().className).toContain("live-indicator--stale");
    expect(liveChip().textContent).toContain("Stale · retrying");
    expect(await screen.findByText("1,284")).toBeTruthy();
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
        if (down) {
          return jsonResponse({ error: "store unavailable" }, 500);
        }
        return ok(input, init);
      }),
    );
    renderWithProviders(<OverviewPage />);
    expect(await screen.findByText("Couldn't load overview data")).toBeTruthy();
    expect(liveChip().className).toContain("live-indicator--offline");

    down = false;
    screen.getByRole("button", { name: "Refresh now" }).click();
    expect(await screen.findByText("Live · 5s")).toBeTruthy();
    await waitFor(() =>
      expect(screen.queryByText("Couldn't load overview data")).toBeNull(),
    );
    expect(liveChip().className).toContain("live-indicator--live");
    expect(await screen.findByText("1,284")).toBeTruthy();
  });
});
