import { describe, expect, it } from "vitest";
import {
  formatAbsoluteTimestamp,
  formatBytes,
  formatClock,
  formatCompactCount,
  formatCount,
  formatDuration,
  formatRelative,
  formatRange,
  formatTimestamp,
  isZeroTime,
  isWithinRetention,
  replayableUntil,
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

  it("formats byte sizes in kibibytes", () => {
    expect(formatBytes(0)).toBe("0 B");
    expect(formatBytes(512)).toBe("512 B");
    expect(formatBytes(3482)).toBe("3.4 KB");
    expect(formatBytes(1024)).toBe("1 KB");
  });

  it("formats an attempt duration", () => {
    expect(
      formatDuration("2026-11-11T12:00:00.000Z", "2026-11-11T12:00:00.312Z"),
    ).toBe("312ms");
    expect(
      formatDuration("2026-11-11T12:00:00.000Z", "2026-11-11T12:00:01.200Z"),
    ).toBe("1.2s");
    expect(
      formatDuration("2026-11-11T12:00:00.000Z", "2026-11-11T12:00:10.000Z"),
    ).toBe("10s");
    expect(formatDuration("0001-01-01T00:00:00Z", "2026-11-11T12:00:00Z")).toBe(
      undefined,
    );
  });

  it("treats year-1 timestamps as empty", () => {
    expect(isZeroTime("0001-01-01T00:00:00Z")).toBe(true);
    expect(isZeroTime("2026-11-11T12:00:00Z")).toBe(false);
  });

  it("adds seven days for the replayable-until instant", () => {
    expect(replayableUntil("2026-11-11T12:02:11.204Z")).toBe(
      "2026-11-18T12:02:11.204Z",
    );
    expect(formatAbsoluteTimestamp("2026-11-18T12:02:11.204Z")).toMatch(/18/);
    expect(
      formatAbsoluteTimestamp("2026-11-18T12:02:11.204Z", {
        milliseconds: true,
        timeZoneName: true,
        timeZone: "Africa/Johannesburg",
      }),
    ).toMatch(/11\.204.*\b(SAST|GMT\+2)\b/);
  });
});

describe("isWithinRetention", () => {
  const created = "2026-11-11T12:02:11.204Z";

  it("is true before the seven days are up", () => {
    expect(
      isWithinRetention(created, Date.parse("2026-11-18T12:02:11.203Z")),
    ).toBe(true);
  });

  it("is false once the seven days are up", () => {
    expect(
      isWithinRetention(created, Date.parse("2026-11-18T12:02:11.204Z")),
    ).toBe(false);
  });

  it("is false for an unparseable timestamp", () => {
    expect(isWithinRetention("nope", Date.parse(created))).toBe(false);
  });
});

describe("formatRelative", () => {
  const now = Date.parse("2026-11-11T12:00:00Z");
  const ago = (seconds: number) => new Date(now - seconds * 1000).toISOString();

  it("reads as a short relative time", () => {
    expect(formatRelative(ago(5), now)).toBe("just now");
    expect(formatRelative(ago(59), now)).toBe("just now");
    expect(formatRelative(ago(60), now)).toBe("1m ago");
    expect(formatRelative(ago(59 * 60), now)).toBe("59m ago");
    expect(formatRelative(ago(3 * 3600), now)).toBe("3h ago");
    expect(formatRelative(ago(2 * 86400), now)).toBe("2d ago");
  });

  it("treats a future time as just now and passes junk through", () => {
    expect(formatRelative(ago(-30), now)).toBe("just now");
    expect(formatRelative("not a date", now)).toBe("not a date");
  });
});
