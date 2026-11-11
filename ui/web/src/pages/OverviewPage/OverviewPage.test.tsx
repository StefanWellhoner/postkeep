import { describe, expect, it } from "vitest";
import { screen } from "@testing-library/react";
import App from "../../App";
import OverviewPage from "./OverviewPage";
import NotFoundPage from "../NotFoundPage";
import { renderWithProviders, stubApi } from "../../test/render";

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
});
