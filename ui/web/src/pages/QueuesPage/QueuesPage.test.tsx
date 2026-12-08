import { describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor } from "@testing-library/react";
import QueuesPage from "./QueuesPage";
import { queueFixture } from "../../test/fixtures";
import {
  jsonResponse,
  liveChip,
  renderWithProviders,
  stubApi,
} from "../../test/render";

describe("QueuesPage", () => {
  it("shows queue depth, paused state, and confirms pause", async () => {
    const fetchMock = stubApi();
    renderWithProviders(<QueuesPage />, { route: "/queues" });
    expect(await screen.findByText("default")).toBeTruthy();
    expect(screen.getAllByText("Active").length).toBeGreaterThan(0);
    expect(screen.getAllByText("Paused").length).toBeGreaterThan(0);
    expect(screen.getByText("mail is paused")).toBeTruthy();

    const [firstPause] = screen.getAllByRole("button", { name: "Pause" });
    if (!firstPause) throw new Error("expected a Pause button");
    fireEvent.click(firstPause);
    expect(
      await screen.findByRole("heading", { name: "Pause queue “default”?" }),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Pause queue" }));

    await waitFor(() => {
      const pauseCall = fetchMock.mock.calls.find((call) =>
        String(call[0]).includes("/api/queues/default/pause"),
      );
      expect(pauseCall).toBeTruthy();
      expect((pauseCall?.[1] as RequestInit | undefined)?.method).toBe("POST");
    });
  });

  it("confirms resume from the paused banner", async () => {
    const fetchMock = stubApi({
      queues: {
        queues: [
          queueFixture(2, "mail", { paused: true, depth: 38, running: 0 }),
        ],
      },
    });
    renderWithProviders(<QueuesPage />, { route: "/queues" });
    expect(await screen.findByText("mail is paused")).toBeTruthy();
    const [firstResume] = screen.getAllByRole("button", { name: "Resume" });
    if (!firstResume) throw new Error("expected a Resume button");
    fireEvent.click(firstResume);
    expect(
      await screen.findByRole("heading", { name: "Resume queue “mail”?" }),
    ).toBeTruthy();
    fireEvent.click(screen.getByRole("button", { name: "Resume queue" }));
    await waitFor(() => {
      expect(
        fetchMock.mock.calls.some((call) =>
          String(call[0]).includes("/api/queues/mail/resume"),
        ),
      ).toBe(true);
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
        if (String(input).startsWith("/api/queues")) {
          return jsonResponse({ error: "store unavailable" }, 500);
        }
        return ok(input, init);
      }),
    );
    renderWithProviders(<QueuesPage />, { route: "/queues" });
    expect(await screen.findByText("Couldn't load queues")).toBeTruthy();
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
        if (down && String(input).startsWith("/api/queues")) {
          return jsonResponse({ error: "store unavailable" }, 500);
        }
        return ok(input, init);
      }),
    );
    renderWithProviders(<QueuesPage />, { route: "/queues" });
    expect(await screen.findByText("Couldn't load queues")).toBeTruthy();
    expect(liveChip().className).toContain("live-indicator--offline");

    down = false;
    screen.getByRole("button", { name: "Refresh now" }).click();
    expect(await screen.findByText("Live · 5s")).toBeTruthy();
    await waitFor(() =>
      expect(screen.queryByText("Couldn't load queues")).toBeNull(),
    );
    expect(liveChip().className).toContain("live-indicator--live");
  });
});
