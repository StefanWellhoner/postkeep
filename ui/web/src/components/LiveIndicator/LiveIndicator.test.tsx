import { describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";
import LiveIndicator from "./LiveIndicator";
import {
  liveLabel,
  liveSpokenLabel,
  liveStatusFromQuery,
  resolvePageLive,
} from "./liveStatus";
import { countsFixture } from "../../test/fixtures";
import { jsonResponse, renderWithProviders } from "../../test/render";

describe("liveStatusFromQuery", () => {
  const base = { isError: false, failureCount: 0, isSuccess: false };

  it("stays live before the first response", () => {
    expect(liveStatusFromQuery(base)).toBe("live");
  });

  it("is live after a successful poll", () => {
    expect(liveStatusFromQuery({ ...base, data: {}, isSuccess: true })).toBe(
      "live",
    );
  });

  it("goes stale on the first failed poll while data is on screen", () => {
    // TanStack is still retrying: failureCount is 1 but isError is false.
    expect(
      liveStatusFromQuery({
        ...base,
        data: {},
        isSuccess: true,
        failureCount: 1,
      }),
    ).toBe("stale");
    expect(
      liveStatusFromQuery({
        ...base,
        data: {},
        isError: true,
        failureCount: 2,
      }),
    ).toBe("stale");
  });

  it("is offline when the first load fails", () => {
    expect(liveStatusFromQuery({ ...base, failureCount: 1 })).toBe("offline");
    expect(liveStatusFromQuery({ ...base, isError: true })).toBe("offline");
  });
});

describe("resolvePageLive", () => {
  const idle = { isError: false, failureCount: 0, isSuccess: true, data: {} };
  const firstFail = { isError: false, failureCount: 1, isSuccess: false };
  const stale = { isError: false, failureCount: 1, isSuccess: true, data: {} };

  it("hides the chip on a first-load page error even if counts are live", () => {
    expect(resolvePageLive([firstFail], idle)).toEqual({
      status: "offline",
      hideChip: true,
    });
  });

  it("shows Stale in sync when the page poll fails with cached data", () => {
    expect(resolvePageLive([stale], idle)).toEqual({
      status: "stale",
      hideChip: false,
    });
  });

  it("goes stale if a counts poll fails while the page is live", () => {
    expect(resolvePageLive([idle], stale)).toEqual({
      status: "stale",
      hideChip: false,
    });
  });
});

describe("liveLabel", () => {
  it("uses the PK-44 copy", () => {
    expect(liveLabel("live")).toBe("Live · 5s");
    expect(liveLabel("stale")).toBe("Stale · retrying");
    expect(liveLabel("offline")).toBe("Offline");
    expect(liveSpokenLabel("live")).toBe("Live, 5 seconds");
    expect(liveSpokenLabel("stale")).toBe("Stale, retrying");
    expect(liveSpokenLabel("offline")).toBe("Offline");
  });
});

function chip(): HTMLElement {
  const el = document.querySelector<HTMLElement>(".live-indicator");
  if (!el) throw new Error("no live indicator");
  return el;
}

function announcement(): string {
  return chip().querySelector('[aria-live="polite"]')?.textContent ?? "";
}

describe("LiveIndicator", () => {
  it("shows a muted Offline chip when the first load fails", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(() => jsonResponse({ error: "down" }, 500)),
    );
    renderWithProviders(<LiveIndicator />);
    await waitFor(() =>
      expect(chip().className).toContain("live-indicator--offline"),
    );
    expect(chip().textContent).toContain("Offline");
    expect(announcement()).toBe("Offline");
  });

  it("goes stale on a failed poll and recovers to Live", async () => {
    let fail = false;
    vi.stubGlobal(
      "fetch",
      vi.fn(() =>
        fail
          ? jsonResponse({ error: "down" }, 500)
          : jsonResponse(countsFixture),
      ),
    );
    const { queryClient } = renderWithProviders(<LiveIndicator />);
    expect(await screen.findByText("Live · 5s")).toBeTruthy();
    // First load is silent: nothing is announced until the chip leaves Live.
    expect(announcement()).toBe("");

    fail = true;
    await queryClient.refetchQueries();
    expect(await screen.findByText("Stale · retrying")).toBeTruthy();
    expect(chip().className).toContain("live-indicator--stale");
    expect(announcement()).toBe("Stale, retrying");

    fail = false;
    await queryClient.refetchQueries();
    await waitFor(() => expect(screen.getByText("Live · 5s")).toBeTruthy());
    expect(announcement()).toBe("Live, 5 seconds");
  });
});
