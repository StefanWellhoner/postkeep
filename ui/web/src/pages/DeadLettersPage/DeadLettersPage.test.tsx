import { describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import DeadLettersPage from "./DeadLettersPage";
import { deadLetterFixture, jobFixture } from "../../test/fixtures";
import { liveChip, renderWithProviders, stubApi } from "../../test/render";

const rows = [
  deadLetterFixture(7, {
    kind: "forward.http",
    queue: "ci-bridge",
    attempt: 5,
    max_attempts: 5,
    original_max_attempts: 5,
    failure_reason: "exhausted",
    last_error: "HTTP 502 from orders-svc",
  }),
  deadLetterFixture(8, {
    kind: "mail.send",
    queue: "mail",
    attempt: 1,
    max_attempts: 5,
    original_max_attempts: 5,
    failure_reason: "permanent",
    last_error: "invalid recipient",
  }),
  deadLetterFixture(9, {
    kind: "mail.send",
    queue: "mail",
    attempt: 2,
    max_attempts: 2,
    original_max_attempts: 2,
    failure_reason: "lease_expired",
    last_error: "lease expired",
  }),
];

function bodyOf(calls: unknown[]): unknown {
  return calls.at(-1);
}

describe("DeadLettersPage", () => {
  it("lists dead jobs with a Reason pill, attempts and last error", async () => {
    stubApi({ deadLetters: { jobs: rows } });
    renderWithProviders(<DeadLettersPage />, { route: "/dead-letters" });

    expect(await screen.findByText("job 7")).toBeTruthy();
    expect(screen.getByRole("columnheader", { name: "Reason" })).toBeTruthy();
    expect(screen.getByText("Retries exhausted")).toBeTruthy();
    expect(screen.getByText("Permanent")).toBeTruthy();
    expect(screen.getByText("Lease expired")).toBeTruthy();
    expect(screen.getByText("5/5")).toBeTruthy();
    expect(screen.getByText("1/5")).toBeTruthy();
    expect(screen.getByText("HTTP 502 from orders-svc")).toBeTruthy();
    expect(
      screen.getByText(
        /failed for good: out of retries, a permanent error, or an expired lease/,
      ),
    ).toBeTruthy();
    expect(
      screen.getByText(/They also show under Failed in Jobs/),
    ).toBeTruthy();
    expect(
      screen.getByRole("table", { name: "Dead letter jobs" }),
    ).toBeTruthy();
  });

  it("selects rows, shows the bulk bar and clears the selection", async () => {
    stubApi({ deadLetters: { jobs: rows } });
    renderWithProviders(<DeadLettersPage />, { route: "/dead-letters" });
    await screen.findByText("job 7");

    expect(screen.getByRole("combobox", { name: "Queue" })).toBeTruthy();
    fireEvent.click(screen.getByRole("checkbox", { name: "Select job 7" }));

    // The bulk bar replaces the filter row.
    expect(screen.queryByRole("combobox", { name: "Queue" })).toBeNull();
    expect(screen.getByText("1 selected")).toBeTruthy();
    expect(
      screen.getByText("Selection applies to this page only"),
    ).toBeTruthy();
    const header = screen.getByRole<HTMLInputElement>("checkbox", {
      name: "Select all jobs on this page",
    });
    expect(header.indeterminate).toBe(true);

    fireEvent.click(header);
    expect(screen.getByText("3 selected")).toBeTruthy();
    expect(header.checked).toBe(true);
    expect(header.indeterminate).toBe(false);
    expect(
      screen.getByRole("button", { name: "Re-queue 3 jobs" }),
    ).toBeTruthy();

    fireEvent.click(screen.getByRole("button", { name: "Clear selection" }));
    expect(screen.queryByText("3 selected")).toBeNull();
    expect(screen.getByRole("combobox", { name: "Queue" })).toBeTruthy();
  });

  it("confirms with a fresh-retries note and re-queues the selection", async () => {
    const onRequeue = vi.fn();
    stubApi({
      deadLetters: { jobs: rows },
      requeue: {
        requeued: rows.map((job) =>
          jobFixture(job.id, { queue: job.queue, state: "pending" }),
        ),
        skipped: [],
      },
      onRequeue,
    });
    renderWithProviders(<DeadLettersPage />, { route: "/dead-letters" });
    await screen.findByText("job 7");

    fireEvent.click(
      screen.getByRole("checkbox", { name: "Select all jobs on this page" }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Re-queue 3 jobs" }));

    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByRole("heading", { name: "Re-queue 3 jobs?" }),
    ).toBeTruthy();
    expect(
      within(dialog).getByText(/with a fresh set of retries/),
    ).toBeTruthy();
    // The attempt counter is not reset: 5/5 → 6 of 10, 1/5 → 2 of 6, 2/2 → 3 of 4.
    expect(
      within(dialog).getByText(
        "Next runs are attempt 6 of 10, 2 of 6, 3 of 4.",
      ),
    ).toBeTruthy();

    fireEvent.click(
      within(dialog).getByRole("button", { name: "Re-queue 3 jobs" }),
    );
    await waitFor(() => {
      expect(onRequeue).toHaveBeenCalledWith({ ids: [7, 8, 9] });
    });
    expect(await screen.findByText("3 jobs re-queued")).toBeTruthy();
    expect(
      screen.getByText(
        "Back on ci-bridge and mail with a fresh set of retries.",
      ),
    ).toBeTruthy();
    // Re-queued ids leave the selection.
    await waitFor(() => {
      expect(screen.queryByText("3 selected")).toBeNull();
    });
  });

  it("re-queues one job from the row button", async () => {
    const onRequeue = vi.fn();
    stubApi({
      deadLetters: { jobs: rows },
      requeue: { requeued: [jobFixture(8, { queue: "mail" })], skipped: [] },
      onRequeue,
    });
    renderWithProviders(<DeadLettersPage />, { route: "/dead-letters" });
    await screen.findByText("job 8");

    fireEvent.click(screen.getByRole("button", { name: "Re-queue job 8" }));
    const dialog = await screen.findByRole("dialog");
    expect(
      within(dialog).getByRole("heading", { name: "Re-queue job 8?" }),
    ).toBeTruthy();
    expect(
      within(dialog).getByText("Next run is attempt 2 of 6."),
    ).toBeTruthy();
    fireEvent.click(
      within(dialog).getByRole("button", { name: "Re-queue 1 job" }),
    );
    await waitFor(() => {
      expect(onRequeue).toHaveBeenCalledWith({ ids: [8] });
    });
    expect(await screen.findByText("1 job re-queued")).toBeTruthy();
  });

  it("reports a partial result and keeps skipped rows selected", async () => {
    stubApi({
      deadLetters: { jobs: rows },
      requeue: {
        requeued: [jobFixture(7, { queue: "ci-bridge" })],
        skipped: [{ id: 9, reason: "no_longer_failed" }],
      },
    });
    renderWithProviders(<DeadLettersPage />, { route: "/dead-letters" });
    await screen.findByText("job 7");

    fireEvent.click(screen.getByRole("checkbox", { name: "Select job 7" }));
    fireEvent.click(screen.getByRole("checkbox", { name: "Select job 9" }));
    fireEvent.click(screen.getByRole("button", { name: "Re-queue 2 jobs" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(
      within(dialog).getByRole("button", { name: "Re-queue 2 jobs" }),
    );

    // Board 10: the warning banner carries the summary; there is no toast.
    await waitFor(() => {
      expect(screen.getByText("1 re-queued, 1 skipped")).toBeTruthy();
    });
    expect(screen.getAllByText("1 re-queued, 1 skipped")).toHaveLength(1);
    expect(screen.getByText("job 9 skipped: no longer failed.")).toBeTruthy();
    // The skipped row stays selected.
    expect(screen.getByText("1 selected")).toBeTruthy();
    expect(
      screen.getByRole<HTMLInputElement>("checkbox", { name: "Select job 9" })
        .checked,
    ).toBe(true);

    const banner = screen
      .getByText("job 9 skipped: no longer failed.")
      .closest<HTMLElement>(".banner");
    expect(banner).not.toBeNull();
    fireEvent.click(
      within(banner as HTMLElement).getByRole("button", { name: "Dismiss" }),
    );
    expect(screen.queryByText("job 9 skipped: no longer failed.")).toBeNull();
  });

  it("shows the request error in a toast and keeps the selection", async () => {
    stubApi({
      deadLetters: { jobs: rows },
      requeue: { error: "invalid ids" },
      requeueStatus: 400,
    });
    renderWithProviders(<DeadLettersPage />, { route: "/dead-letters" });
    await screen.findByText("job 7");

    fireEvent.click(screen.getByRole("checkbox", { name: "Select job 7" }));
    fireEvent.click(screen.getByRole("button", { name: "Re-queue 1 job" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(
      within(dialog).getByRole("button", { name: "Re-queue 1 job" }),
    );

    expect(await screen.findByText("Couldn't re-queue jobs")).toBeTruthy();
    expect(screen.getByText("invalid ids")).toBeTruthy();
    expect(screen.getByText("1 selected")).toBeTruthy();
  });

  it("shows a generic request error for a network failure", async () => {
    stubApi({ deadLetters: { jobs: rows }, requeueNetworkError: true });
    renderWithProviders(<DeadLettersPage />, { route: "/dead-letters" });
    await screen.findByText("job 7");

    fireEvent.click(screen.getByRole("button", { name: "Re-queue job 7" }));
    const dialog = await screen.findByRole("dialog");
    fireEvent.click(
      within(dialog).getByRole("button", { name: "Re-queue 1 job" }),
    );
    expect(await screen.findByText("Couldn't re-queue jobs")).toBeTruthy();
    expect(
      screen.getByText("Please try again. Your selection was kept."),
    ).toBeTruthy();
  });

  it("sends one request even when Confirm is clicked twice", async () => {
    let release: () => void = () => undefined;
    const requeueWait = new Promise<void>((resolve) => {
      release = resolve;
    });
    const onRequeue = vi.fn();
    stubApi({
      deadLetters: { jobs: rows },
      requeue: { requeued: [jobFixture(7)], skipped: [] },
      requeueWait,
      onRequeue,
    });
    renderWithProviders(<DeadLettersPage />, { route: "/dead-letters" });
    await screen.findByText("job 7");

    fireEvent.click(screen.getByRole("button", { name: "Re-queue job 7" }));
    const dialog = await screen.findByRole("dialog");
    const confirm = within(dialog).getByRole("button", {
      name: "Re-queue 1 job",
    });
    fireEvent.click(confirm);
    fireEvent.click(confirm);
    release();
    await screen.findByText("1 job re-queued");
    expect(onRequeue).toHaveBeenCalledTimes(1);
    expect(bodyOf(onRequeue.mock.calls.map((call) => call[0]))).toEqual({
      ids: [7],
    });
  });

  it("shows the load-failure banner with the error string and the Offline chip", async () => {
    stubApi({
      deadLetters: { error: "list dead letters" },
      deadLettersStatus: 500,
    });
    renderWithProviders(<DeadLettersPage />, { route: "/dead-letters" });

    expect(await screen.findByText("Couldn't load dead letters")).toBeTruthy();
    expect(screen.getByText("list dead letters")).toBeTruthy();
    expect(screen.getByRole("button", { name: "Refresh now" })).toBeTruthy();
    expect(screen.queryByText("No dead jobs")).toBeNull();
    expect(
      screen.getByRole("table", { name: "Dead letter jobs" }),
    ).toBeTruthy();
    expect(screen.getByRole("columnheader", { name: "Reason" })).toBeTruthy();
    expect(document.querySelectorAll(".skeleton").length).toBeGreaterThan(0);
    await waitFor(() => {
      expect(liveChip().textContent).toContain("Offline");
    });
  });

  it("shows the empty state only after a successful empty load", async () => {
    stubApi({ deadLetters: { jobs: [] } });
    renderWithProviders(<DeadLettersPage />, { route: "/dead-letters" });

    expect(await screen.findByText("No dead jobs")).toBeTruthy();
    expect(
      screen.getByText(
        /fail for good — out of retries, a permanent error, or an expired lease/,
      ),
    ).toBeTruthy();
    const link = screen.getByRole("link", { name: "View jobs" });
    expect(link.getAttribute("href")).toBe("/jobs");
  });

  it("passes the queue filter to the API", async () => {
    const fetchMock = stubApi({ deadLetters: { jobs: rows } });
    renderWithProviders(<DeadLettersPage />, {
      route: "/dead-letters?queue=mail",
    });
    await screen.findByText("job 8");
    await waitFor(() => {
      expect(
        fetchMock.mock.calls.some((call) =>
          String(call[0]).includes("/api/dead-letters?limit=21&queue=mail"),
        ),
      ).toBe(true);
    });
  });

  it("shows a neutral Failed pill for an unknown failure_reason and still lists the job", async () => {
    stubApi({
      deadLetters: {
        jobs: [deadLetterFixture(7, { failure_reason: "mystery" })],
      },
    });
    renderWithProviders(<DeadLettersPage />, { route: "/dead-letters" });

    expect(await screen.findByText("job 7")).toBeTruthy();
    const pill = screen.getByText("Failed");
    expect(pill.className).toContain("status-badge--color-neutral");
    expect(screen.queryByText("mystery")).toBeNull();
  });

  it("drops selected ids when their rows leave the page", async () => {
    const data = { deadLetters: { jobs: rows } };
    stubApi(data);
    const { queryClient } = renderWithProviders(<DeadLettersPage />, {
      route: "/dead-letters",
    });
    await screen.findByText("job 7");

    fireEvent.click(screen.getByRole("checkbox", { name: "Select job 7" }));
    expect(screen.getByText("1 selected")).toBeTruthy();
    expect(
      screen.getByRole<HTMLInputElement>("checkbox", { name: "Select job 7" })
        .checked,
    ).toBe(true);

    data.deadLetters = { jobs: rows.filter((job) => job.id !== 7) };
    await queryClient.invalidateQueries({ queryKey: ["dead-letters"] });
    await waitFor(() => {
      expect(screen.queryByText("job 7")).toBeNull();
    });
    expect(screen.queryByText("1 selected")).toBeNull();
    expect(screen.getByRole("combobox", { name: "Queue" })).toBeTruthy();

    data.deadLetters = { jobs: rows };
    await queryClient.invalidateQueries({ queryKey: ["dead-letters"] });
    await screen.findByText("job 7");
    expect(
      screen.getByRole<HTMLInputElement>("checkbox", { name: "Select job 7" })
        .checked,
    ).toBe(false);
    expect(screen.queryByText("1 selected")).toBeNull();
  });
});
