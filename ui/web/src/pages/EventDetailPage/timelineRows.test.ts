import { describe, expect, it } from "vitest";
import { timelineFixture } from "../../test/fixtures";
import { parseEventId, rowsFromTimeline } from "./timelineRows";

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
