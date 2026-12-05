import { describe, expect, it } from "vitest";
import { navigationForCounts } from "./appNav";
import { countsFixture } from "./test/fixtures";

function deadLetterItem(failed: number | undefined) {
  const counts =
    failed === undefined
      ? undefined
      : { ...countsFixture, jobs: { ...countsFixture.jobs, failed } };
  const processing = navigationForCounts(counts).find(
    (section) => section.label === "Processing",
  );
  return processing?.items.find((item) => item.label === "Dead letter");
}

describe("navigationForCounts", () => {
  it("puts Dead letter under Processing after Queues", () => {
    const processing = navigationForCounts(countsFixture).find(
      (section) => section.label === "Processing",
    );
    expect(processing?.items.map((item) => item.label)).toEqual([
      "Jobs",
      "Queues",
      "Dead letter",
    ]);
    expect(deadLetterItem(12)).toMatchObject({
      to: "/dead-letters",
      count: "12",
    });
  });

  it("hides the Dead letter count at zero and while counts load", () => {
    expect(deadLetterItem(0)?.count).toBeUndefined();
    expect(deadLetterItem(undefined)?.count).toBeUndefined();
    expect(deadLetterItem(1500)?.count).toBe("1.5k");
  });
});
