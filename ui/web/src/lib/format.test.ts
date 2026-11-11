import { describe, expect, it } from "vitest";
import {
  formatClock,
  formatCompactCount,
  formatCount,
  formatRange,
  formatTimestamp,
} from "./format";

describe("format helpers", () => {
  it("formats thousands separators in en-US", () => {
    expect(formatCount(1284)).toBe("1,284");
    expect(formatCount(0)).toBe("0");
  });

  it("compacts sidebar counts with a lowercase k", () => {
    expect(formatCompactCount(842)).toBe("842");
    expect(formatCompactCount(1200)).toBe("1.2k");
    expect(formatCompactCount(8705)).toBe("8.7k");
  });

  it("formats a page range with an optional total", () => {
    expect(formatRange(1, 20, 1284)).toBe("Showing 1-20 of 1,284");
    expect(formatRange(21, 25)).toBe("Showing 21-25");
    expect(formatRange(0, -1, 0)).toBe("Showing 0 of 0");
  });

  it("includes the date when the timestamp is on another local day", () => {
    const value = "2020-01-15T15:04:05Z";
    const now = new Date("2026-11-11T12:00:00Z");
    expect(formatTimestamp(value, { now })).toMatch(/15/);
    expect(formatTimestamp(value, { now })).toMatch(/Jan/);
  });

  it("formats a clock time for scheduled jobs", () => {
    expect(formatClock("2026-11-11T13:00:00Z")).toMatch(/\d{2}:\d{2}/);
  });
});
