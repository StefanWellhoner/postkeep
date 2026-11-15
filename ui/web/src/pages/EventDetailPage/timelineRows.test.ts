import { describe, expect, it } from "vitest";
import { retriedPendingTimeline, timelineFixture } from "../../test/fixtures";
import {
  isManualRetryQueued,
  parseEventId,
  queuedRetryDetail,
  rowsFromTimeline,
} from "./timelineRows";

describe("rowsFromTimeline", () => {
  it("groups matches and appends a final state after the last attempt", () => {
    const rows = rowsFromTimeline(timelineFixture());
    expect(rows.map((row) => row.type)).toEqual([
      "arrival",
      "matches",
      "job",
      "attempt",
      "attempt",
      "attempt",
      "final",
    ]);
    const finals = rows.filter((row) => row.type === "final");
    expect(finals).toHaveLength(1);
    if (finals[0]?.type === "final") {
      expect(finals[0].job.state).toBe("failed");
      expect(finals[0].job.attempt).toBe(3);
    }
  });

  it("does not invent a final row for a running job", () => {
    const timeline = timelineFixture();
    const job = timeline.jobs[0];
    if (!job) {
      throw new Error("expected a job");
    }
    job.state = "running";
    job.attempt = 1;
    job.attempts = job.attempts.slice(0, 1);
    timeline.entries = timeline.entries.slice(0, 4);
    const types = rowsFromTimeline(timeline).map((row) => row.type);
    expect(types).toEqual(["arrival", "matches", "job", "attempt"]);
  });

  it("keeps the failed row and appends a queued entry after a manual retry", () => {
    const rows = rowsFromTimeline(retriedPendingTimeline());
    const types = rows.map((row) => row.type);
    expect(types).toEqual([
      "arrival",
      "matches",
      "job",
      "attempt",
      "attempt",
      "attempt",
      "final",
      "queued",
    ]);
    const exhausted = rows.find((row) => row.type === "final");
    const queued = rows.find((row) => row.type === "queued");
    if (exhausted?.type !== "final" || queued?.type !== "queued") {
      throw new Error("expected final and queued rows");
    }
    expect(exhausted.job.state).toBe("failed");
    expect(exhausted.currentState).toBe("pending");
    expect(exhausted.job.attempt).toBe(3);
    expect(exhausted.job.max_attempts).toBe(3);
    expect(queuedRetryDetail(queued.job)).toBe(
      "Next attempt 4 of 6 · same target",
    );
  });
});

describe("isManualRetryQueued", () => {
  it("uses original_max_attempts, not a raised max alone", () => {
    const retried = retriedPendingTimeline().jobs[0];
    if (!retried) {
      throw new Error("expected a job");
    }
    expect(isManualRetryQueued(retried)).toBe(true);

    const notRetried = { ...retried, max_attempts: 3, original_max_attempts: 3 };
    expect(isManualRetryQueued(notRetried)).toBe(false);
  });
});

describe("parseEventId", () => {
  it("accepts positive integer ids only", () => {
    expect(parseEventId("21")).toBe(21);
    expect(parseEventId("0")).toBeUndefined();
    expect(parseEventId("-1")).toBeUndefined();
    expect(parseEventId("abc")).toBeUndefined();
    expect(parseEventId(undefined)).toBeUndefined();
  });
});
