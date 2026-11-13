import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen } from "@testing-library/react";
import { Route, Routes } from "react-router";
import EventDetailPage from "./EventDetailPage";
import { encodeBody, timelineFixture } from "../../test/fixtures";
import { renderWithProviders, stubApi } from "../../test/render";

function renderDetail(route: string) {
  return renderWithProviders(
    <Routes>
      <Route path="/events/:eventId" element={<EventDetailPage />} />
    </Routes>,
    { route },
  );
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

  it("shows Replay disabled and unwired Retry/Cancel slots", async () => {
    stubApi();
    renderDetail("/events/21");
    const replay = await screen.findByRole("button", { name: "Replay event" });
    expect(replay.hasAttribute("disabled")).toBe(true);
    const retry = screen.getByRole("button", { name: "Retry job" });
    const cancel = screen.getByRole("button", { name: "Cancel job" });
    expect(retry.hasAttribute("disabled")).toBe(true);
    expect(cancel.hasAttribute("disabled")).toBe(true);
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
});
