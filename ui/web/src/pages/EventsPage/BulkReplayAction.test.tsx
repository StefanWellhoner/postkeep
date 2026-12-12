import { describe, expect, it } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import EventsPage from "./EventsPage";
import { renderWithProviders, stubApi } from "../../test/render";

type Body = Record<string, unknown>;

function result(over: Partial<Record<string, unknown>> = {}) {
  return {
    dry_run: true,
    matched: 1240,
    max: 10000,
    over_limit: false,
    replayed: 0,
    jobs: 0,
    skipped: 0,
    ...over,
  };
}

async function openDialog() {
  fireEvent.click(
    await screen.findByRole("button", { name: "Replay matching" }),
  );
  return screen.getByRole("dialog", { name: "Replay matching events?" });
}

describe("BulkReplayAction", () => {
  it("counts with a dry run, confirms, then replays the same window", async () => {
    const calls: Body[] = [];
    stubApi({
      bulkReplay: (body) => {
        calls.push(body);
        return body.dry_run
          ? { data: result() }
          : {
              data: result({
                dry_run: false,
                replayed: 1240,
                jobs: 1300,
                skipped: 2,
              }),
            };
      },
    });
    renderWithProviders(<EventsPage />, {
      route: "/events?input=github&received=24h&has_failed_jobs=1",
    });
    const dialog = await openDialog();
    expect(
      await within(dialog).findByText("This will replay 1,240 events."),
    ).toBeTruthy();
    const dry = calls[0];
    expect(dry).toMatchObject({
      input: "github",
      has_failed_jobs: true,
      dry_run: true,
    });
    expect(typeof dry?.received_after).toBe("string");
    expect(typeof dry?.received_before).toBe("string");

    fireEvent.click(
      within(dialog).getByRole("button", { name: "Replay 1,240 events" }),
    );
    expect(
      await screen.findByText(
        "Replayed 1,240 events and created 1,300 new jobs. 2 events purged before replay were skipped. Earlier jobs are unchanged.",
      ),
    ).toBeTruthy();
    expect(calls).toHaveLength(2);
    expect(calls[1]).toMatchObject({
      input: "github",
      has_failed_jobs: true,
      dry_run: false,
      received_after: dry?.received_after,
      received_before: dry?.received_before,
    });
  });

  it("blocks a run over the cap and says why", async () => {
    const calls: Body[] = [];
    stubApi({
      bulkReplay: (body) => {
        calls.push(body);
        return { data: result({ matched: 12345, over_limit: true }) };
      },
    });
    renderWithProviders(<EventsPage />, { route: "/events" });
    const dialog = await openDialog();
    expect(
      await within(dialog).findByText(
        "These filters match 12,345 events, more than the limit of 10,000 per replay. Narrow the filters and try again.",
      ),
    ).toBeTruthy();
    expect(
      within(dialog).queryByRole("button", { name: /^Replay [\d,]+ events?$/ }),
    ).toBeNull();
    expect(calls).toHaveLength(1);
    expect(calls[0]?.input).toBeUndefined();
    expect(calls[0]?.received_after).toBeUndefined();
  });

  it("says there is nothing to replay when nothing matches", async () => {
    stubApi({ bulkReplay: () => ({ data: result({ matched: 0 }) }) });
    renderWithProviders(<EventsPage />, { route: "/events" });
    const dialog = await openDialog();
    expect(
      await within(dialog).findByText(
        "No events match these filters, so there is nothing to replay.",
      ),
    ).toBeTruthy();
    expect(
      within(dialog).queryByRole("button", { name: /^Replay [\d,]+/ }),
    ).toBeNull();
  });

  it("reports a refused run with the server message", async () => {
    stubApi({
      bulkReplay: (body) =>
        body.dry_run
          ? { data: result({ matched: 3 }) }
          : {
              data: {
                error:
                  "replay matches 10001 events, more than the limit of 10000; narrow the filters",
                matched: 10001,
                max: 10000,
              },
              status: 422,
            },
    });
    renderWithProviders(<EventsPage />, { route: "/events" });
    const dialog = await openDialog();
    fireEvent.click(
      await within(dialog).findByRole("button", { name: "Replay 3 events" }),
    );
    expect(await screen.findByText("Bulk replay failed")).toBeTruthy();
    expect(
      screen.getByText(
        "replay matches 10001 events, more than the limit of 10000; narrow the filters",
      ),
    ).toBeTruthy();
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  });

  it("does not claim nothing was replayed when the connection drops on confirm", async () => {
    stubApi({
      bulkReplay: () => ({ data: result({ matched: 3 }) }),
      bulkReplayNetworkError: true,
    });
    renderWithProviders(<EventsPage />, { route: "/events" });
    const dialog = await openDialog();
    fireEvent.click(
      await within(dialog).findByRole("button", { name: "Replay 3 events" }),
    );
    expect(
      await screen.findByText(
        "Lost contact with postkeepd. The replay may still be running or may have partly completed. Check Jobs before you replay again.",
      ),
    ).toBeTruthy();
    expect(screen.queryByText(/Nothing was replayed/)).toBeNull();
  });

  it("shows the partial counts when a run fails partway", async () => {
    stubApi({
      bulkReplay: (body) =>
        body.dry_run
          ? { data: result({ matched: 3 }) }
          : {
              data: {
                error: "bulk replay failed after replaying 2 events",
                replayed: 2,
                jobs: 2,
                skipped: 0,
              },
              status: 500,
            },
    });
    renderWithProviders(<EventsPage />, { route: "/events" });
    const dialog = await openDialog();
    fireEvent.click(
      await within(dialog).findByRole("button", { name: "Replay 3 events" }),
    );
    expect(
      await screen.findByText("bulk replay failed after replaying 2 events"),
    ).toBeTruthy();
  });

  it("says another bulk replay is running on 409", async () => {
    stubApi({
      bulkReplay: (body) =>
        body.dry_run
          ? { data: result({ matched: 3 }) }
          : {
              data: { error: "a bulk replay is already running" },
              status: 409,
            },
    });
    renderWithProviders(<EventsPage />, { route: "/events" });
    const dialog = await openDialog();
    fireEvent.click(
      await within(dialog).findByRole("button", { name: "Replay 3 events" }),
    );
    expect(
      await screen.findByText(
        "Another bulk replay is already running. Wait for it to finish, then try again.",
      ),
    ).toBeTruthy();
  });
});
