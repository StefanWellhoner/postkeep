import { describe, expect, it } from "vitest";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { Card, SideNav } from "../components";
import OverviewPage from "../pages/OverviewPage";
import SettingsPage from "../pages/SettingsPage";
import { setTheme } from "../hooks/useTheme";
import App from "../App";
import { renderWithProviders, stubApi } from "./render";

describe("PK-68 foundation regressions", () => {
  it("keeps card actions outside a single level-two heading", () => {
    render(<Card title="Jobs by state" actions={<span>Provisional</span>} />);
    const heading = screen.getByRole("heading", {
      level: 2,
      name: "Jobs by state",
    });
    expect(heading.querySelector("div,h1,h2,h3")).toBeNull();
    expect(heading.contains(screen.getByText("Provisional"))).toBe(false);
    expect(screen.getByRole("region", { name: "Jobs by state" })).toBeTruthy();
  });
  it("keeps overview headings clean when live counts are shown", async () => {
    stubApi();
    renderWithProviders(<OverviewPage />);
    expect(await screen.findByText("1,284")).toBeTruthy();
    expect(screen.queryByText("Provisional")).toBeNull();
    expect(screen.getByRole("link", { name: "View all jobs →" })).toBeTruthy();
    expect(document.querySelector("h2 h3, h2 div")).toBeNull();
  });
  it("uses native navigation/list/link roles and aria-current", () => {
    render(
      <MemoryRouter>
        <SideNav
          title="Postkeep"
          sections={[
            {
              items: [
                { label: "Overview", to: "/", end: true },
                { label: "Settings", to: "/settings" },
              ],
            },
          ]}
        />
      </MemoryRouter>,
    );
    expect(screen.getByRole("navigation", { name: "Primary" })).toBeTruthy();
    expect(screen.getByRole("list")).toBeTruthy();
    expect(
      screen
        .getByRole("link", { name: "Overview" })
        .getAttribute("aria-current"),
    ).toBe("page");
    expect(
      screen
        .getByRole("link", { name: "Settings" })
        .hasAttribute("aria-current"),
    ).toBe(false);
    expect(screen.queryByRole("menu")).toBeNull();
  });
  it("locks retention, links helper text and persists keyboard theme selection", () => {
    stubApi();
    setTheme("system");
    renderWithProviders(<SettingsPage />);
    const retention = screen.getByRole("textbox", {
      name: "Retention window",
    }) as HTMLInputElement;
    expect(retention.readOnly).toBe(true);
    expect(retention.value).toBe("7 days");
    expect(
      document.getElementById(retention.getAttribute("aria-describedby") ?? "")
        ?.textContent,
    ).toContain("Fixed in MVP");
    const group = screen.getByRole("radiogroup", { name: "Theme" });
    expect(
      document.getElementById(group.getAttribute("aria-describedby") ?? "")
        ?.textContent,
    ).toContain("System follows");
    const system = screen.getByRole("radio", { name: "System" });
    expect(system.getAttribute("aria-checked")).toBe("true");
    fireEvent.keyDown(system, { key: "Home" });
    expect(
      screen.getByRole("radio", { name: "Light" }).getAttribute("aria-checked"),
    ).toBe("true");
    fireEvent.click(screen.getByRole("radio", { name: "Dark" }));
    expect(localStorage.getItem("postkeep-theme")).toBe("dark");
    expect(document.documentElement.dataset.theme).toBe("dark");
  });
  it("does not invent a host or version in the sidebar", async () => {
    stubApi();
    renderWithProviders(<App />, { route: "/settings" });
    const nav = screen.getByRole("navigation", { name: "Primary" });
    expect(await screen.findByText("Live · 5s")).toBeTruthy();
    expect(nav.textContent).not.toMatch(/\bLive\b/);
    expect(nav.textContent).not.toContain("Preview");
    expect(nav.textContent).not.toContain("Not connected");
    expect(nav.textContent).not.toContain("Mock data");
    expect(nav.textContent).not.toContain("Development preview");
    expect(nav.textContent).toContain("Retention 7 days · SQLite");
    expect(nav.textContent).not.toMatch(
      /pi-5\.local|v\d+\.\d+|build [0-9a-f]{7}/,
    );
  });
  it("marks Settings fixture values as mock", () => {
    stubApi();
    renderWithProviders(<SettingsPage />);
    expect(
      screen.getByText(
        "Basic auth (user: stefan) — or none for local use (mock)",
      ),
    ).toBeTruthy();
    expect(screen.getByText("0.0.0.0:8080 (mock)")).toBeTruthy();
    expect(
      screen.getByText("SQLite - /var/lib/postkeep/postkeep.db (mock)"),
    ).toBeTruthy();
    expect(screen.getByText("Development preview")).toBeTruthy();
  });
});
