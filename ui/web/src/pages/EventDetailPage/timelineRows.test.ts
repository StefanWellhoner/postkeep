import { describe, expect, it } from "vitest";
import {
  replayedTimeline,
  retriedPendingTimeline,
  timelineFixture,
} from "../../test/fixtures";
import {
  groupRowsByRun,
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

    const notRetried = {
      ...retried,
      max_attempts: 3,
      original_max_attempts: 3,
    };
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

describe("groupRowsByRun", () => {
  it("keeps everything in the original run when nothing was replayed", () => {
    const timeline = timelineFixture();
    const groups = groupRowsByRun(timeline, rowsFromTimeline(timeline));
    expect(groups).toHaveLength(1);
    expect(groups[0]?.run.kind).toBe("original");
    expect(groups[0]?.rows).toHaveLength(7);
  });

  it("puts replay-created jobs in a Replay #1 group", () => {
    const timeline = replayedTimeline();
    const groups = groupRowsByRun(timeline, rowsFromTimeline(timeline));
    expect(groups.map((group) => group.run.kind)).toEqual([
      "original",
      "replay",
    ]);
    expect(groups[0]?.rows.map((row) => row.type)).toEqual([
      "arrival",
      "matches",
      "job",
      "attempt",
      "attempt",
      "attempt",
      "final",
    ]);
    expect(groups[1]?.rows.map((row) => row.type)).toEqual([
      "matches",
      "job",
      "attempt",
      "final",
    ]);
    expect(groups[1]?.run).toEqual({
      kind: "replay",
      number: 1,
      at: "2026-11-11T12:10:00.000Z",
      jobCount: 1,
    });
  });

  it("numbers separate replays and counts their jobs", () => {
    const base = replayedTimeline();
    const later = "2026-11-11T13:00:00.000Z";
    const template = base.jobs[0];
    if (!template) throw new Error("fixture has no job");
    const { attempts: _unused, ...info } = template;
    void _unused;
    const extraInfo = [10, 11].map((id) => ({
      ...info,
      id,
      state: "pending" as const,
      attempt: 0,
      last_error: undefined,
      created_at: later,
      scheduled_at: later,
      updated_at: later,
    }));
    const timeline = {
      ...base,
      jobs: [
        ...base.jobs,
        ...extraInfo.map((job) => ({ ...job, attempts: [] })),
      ],
      entries: [
        ...base.entries,
        ...extraInfo.map((job) => ({ kind: "job" as const, at: later, job })),
      ],
    };
    const groups = groupRowsByRun(timeline, rowsFromTimeline(timeline));
    expect(groups.map((group) => group.run)).toEqual([
      { kind: "original", at: base.event.created_at },
      {
        kind: "replay",
        number: 1,
        at: "2026-11-11T12:10:00.000Z",
        jobCount: 1,
      },
      { kind: "replay", number: 2, at: later, jobCount: 2 },
    ]);
    expect(groups[2]?.rows.map((row) => row.type)).toEqual(["job", "job"]);
  });

  it("merges two replays less than RUN_WINDOW_MS apart into one card", () => {
    const base = replayedTimeline();
    const template = base.jobs[1];
    if (!template) throw new Error("fixture has no replay job");
    const { attempts: _unused, ...info } = template;
    void _unused;
    // A second replay 600 ms after Replay #1: inside the 1 s window.
    const soon = "2026-11-11T12:10:00.600Z";
    const second = {
      ...info,
      id: 12,
      state: "pending" as const,
      attempt: 0,
      created_at: soon,
      scheduled_at: soon,
      updated_at: soon,
    };
    const timeline = {
      ...base,
      jobs: [...base.jobs, { ...second, attempts: [] }],
      entries: [
        ...base.entries,
        { kind: "job" as const, at: soon, job: second },
      ],
    };
    const groups = groupRowsByRun(timeline, rowsFromTimeline(timeline));
    expect(groups.map((group) => group.run)).toEqual([
      { kind: "original", at: base.event.created_at },
      {
        kind: "replay",
        number: 1,
        at: "2026-11-11T12:10:00.000Z",
        jobCount: 2,
      },
    ]);
  });

  it("treats the first jobs as a replay when no rule matched at arrival", () => {
    const base = replayedTimeline();
    const timeline = {
      ...base,
      jobs: base.jobs.filter((job) => job.id === 9),
      entries: base.entries.filter(
        (entry) =>
          entry.kind === "arrival" ||
          entry.job?.id === 9 ||
          entry.attempt?.job_id === 9 ||
          entry.match?.job_id === 9,
      ),
    };
    const groups = groupRowsByRun(timeline, rowsFromTimeline(timeline));
    expect(groups.map((group) => group.run.kind)).toEqual([
      "original",
      "replay",
    ]);
    expect(groups[0]?.rows.map((row) => row.type)).toEqual(["arrival"]);
  });
});
