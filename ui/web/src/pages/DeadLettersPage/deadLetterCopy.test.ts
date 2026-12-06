import { describe, expect, it } from "vitest";
import {
  confirmTitle,
  nextRun,
  nextRunsNote,
  partialTitle,
  requeueLabel,
  requeuedMessage,
  requeuedTitle,
  skipReasonLabel,
  deadLetterCopy,
  failureReasonColor,
  failureReasonLabel,
} from "./deadLetterCopy";
import { deadLetterFixture } from "../../test/fixtures";

describe("nextRun", () => {
  const tests = [
    { name: "2 of 2", attempt: 2, original: 2, want: { attempt: 3, of: 4 } },
    { name: "5 of 5", attempt: 5, original: 5, want: { attempt: 6, of: 10 } },
    { name: "1 of 5", attempt: 1, original: 5, want: { attempt: 2, of: 6 } },
  ];
  for (const tt of tests) {
    it(`keeps the counter for a job that died at ${tt.name}`, () => {
      const job = deadLetterFixture(1, {
        attempt: tt.attempt,
        original_max_attempts: tt.original,
      });
      expect(nextRun(job)).toEqual(tt.want);
    });
  }
});

describe("nextRunsNote", () => {
  it("lists a single job", () => {
    expect(
      nextRunsNote([
        deadLetterFixture(1, { attempt: 2, original_max_attempts: 2 }),
      ]),
    ).toBe("Next run is attempt 3 of 4.");
  });

  it("caps the list and counts the rest", () => {
    const jobs = Array.from({ length: 8 }, (_, i) =>
      deadLetterFixture(i + 1, { attempt: 5, original_max_attempts: 5 }),
    );
    expect(nextRunsNote(jobs)).toBe(
      "Next runs are attempt 6 of 10, 6 of 10, 6 of 10, 6 of 10, 6 of 10 and 3 more.",
    );
  });
});

describe("copy helpers", () => {
  it("titles the confirm dialog by selection size", () => {
    expect(confirmTitle([deadLetterFixture(12)])).toBe("Re-queue job 12?");
    expect(confirmTitle([deadLetterFixture(1), deadLetterFixture(2)])).toBe(
      "Re-queue 2 jobs?",
    );
  });

  it("pluralises labels", () => {
    expect(requeueLabel(1)).toBe("Re-queue 1 job");
    expect(requeueLabel(3)).toBe("Re-queue 3 jobs");
    expect(requeuedTitle(1)).toBe("1 job re-queued");
    expect(requeuedTitle(3)).toBe("3 jobs re-queued");
    expect(partialTitle(2, 1)).toBe("2 re-queued, 1 skipped");
  });

  it("names the queues jobs go back to", () => {
    expect(requeuedMessage(["mail"])).toBe(
      "Back on mail with a fresh set of retries.",
    );
    expect(requeuedMessage(["mail", "ci-bridge", "mail"])).toBe(
      "Back on ci-bridge and mail with a fresh set of retries.",
    );
    expect(requeuedMessage(["a", "b", "c"])).toBe(
      "Back on a, b and c with a fresh set of retries.",
    );
  });

  it("explains known skip reasons and passes unknown ones through", () => {
    expect(skipReasonLabel("no_longer_failed")).toBe("no longer failed");
    expect(skipReasonLabel("not_found")).toBe("not found");
    expect(skipReasonLabel("something_new")).toBe("something_new");
  });
});

describe("failureReason fallback", () => {
  it("labels known reasons and falls back to a neutral Failed pill", () => {
    expect(failureReasonLabel("exhausted")).toBe("Retries exhausted");
    expect(failureReasonLabel("permanent")).toBe("Permanent");
    expect(failureReasonLabel("lease_expired")).toBe("Lease expired");
    expect(failureReasonLabel("mystery")).toBe("Failed");
    expect(failureReasonColor("exhausted")).toBe("neutral");
    expect(failureReasonColor("permanent")).toBe("danger");
    expect(failureReasonColor("lease_expired")).toBe("warning");
    expect(failureReasonColor("mystery")).toBe("neutral");
  });
});

describe("page copy", () => {
  it("names Permanent and Lease expired in the intro and empty body", () => {
    expect(deadLetterCopy.intro).toContain(
      "Jobs that failed for good: out of retries, a permanent error, or an expired lease",
    );
    expect(deadLetterCopy.intro).toContain(
      "They also show under Failed in Jobs",
    );
    expect(deadLetterCopy.emptyBody).toContain(
      "out of retries, a permanent error, or an expired lease",
    );
  });
});
