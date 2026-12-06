export function formatCount(value: number): string {
  return new Intl.NumberFormat("en-US").format(value);
}

export function formatCompactCount(value: number): string {
  if (value < 1000) {
    return formatCount(value);
  }
  const compact = new Intl.NumberFormat("en-US", {
    notation: "compact",
    maximumFractionDigits: 1,
  }).format(value);
  return compact.replace(/K$/, "k");
}

const timeOptions: Intl.DateTimeFormatOptions = {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  hour12: false,
};

const timeWithMsOptions: Intl.DateTimeFormatOptions = {
  ...timeOptions,
  fractionalSecondDigits: 3,
};

const dateTimeOptions: Intl.DateTimeFormatOptions = {
  day: "numeric",
  month: "short",
  ...timeOptions,
};

function isSameLocalDay(a: Date, b: Date): boolean {
  return (
    a.getFullYear() === b.getFullYear() &&
    a.getMonth() === b.getMonth() &&
    a.getDate() === b.getDate()
  );
}

export function formatTimestamp(
  value: string,
  options: { milliseconds?: boolean; now?: Date } = {},
): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) {
    return value;
  }
  const now = options.now ?? new Date();
  if (!isSameLocalDay(date, now)) {
    return new Intl.DateTimeFormat(undefined, dateTimeOptions).format(date);
  }
  if (options.milliseconds) {
    return new Intl.DateTimeFormat(undefined, timeWithMsOptions).format(date);
  }
  return new Intl.DateTimeFormat(undefined, timeOptions).format(date);
}

export function formatClock(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) {
    return value;
  }
  return new Intl.DateTimeFormat(undefined, {
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  }).format(date);
}

export function formatRange(
  start: number,
  end: number,
  total?: number,
): string {
  if (end < start || start === 0) {
    return total === undefined
      ? "Showing 0"
      : `Showing 0 of ${formatCount(total)}`;
  }
  const span = `${formatCount(start)}-${formatCount(end)}`;
  if (total === undefined) {
    return `Showing ${span}`;
  }
  return `Showing ${span} of ${formatCount(total)}`;
}

const RETENTION_MS = 7 * 24 * 60 * 60 * 1000;

export function isZeroTime(value: string): boolean {
  const date = new Date(value);
  return Number.isNaN(date.getTime()) || date.getUTCFullYear() <= 1;
}

export function formatAbsoluteTimestamp(
  value: string,
  options: {
    milliseconds?: boolean;
    timeZoneName?: boolean;
    timeZone?: string;
  } = {},
): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) {
    return value;
  }
  const format: Intl.DateTimeFormatOptions = {
    day: "numeric",
    month: "short",
    year: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    second: "2-digit",
    hour12: false,
  };
  if (options.milliseconds) {
    format.fractionalSecondDigits = 3;
  }
  if (options.timeZoneName) {
    format.timeZoneName = "short";
  }
  if (options.timeZone) {
    format.timeZone = options.timeZone;
  }
  return new Intl.DateTimeFormat(undefined, format).format(date);
}

export function formatBytes(bytes: number): string {
  if (bytes < 1024) {
    return `${bytes} B`;
  }
  const kib = bytes / 1024;
  if (kib < 1024) {
    const text =
      kib < 10 || !Number.isInteger(kib) ? kib.toFixed(1) : String(kib);
    return `${text.replace(/\.0$/, "")} KB`;
  }
  const mib = kib / 1024;
  const text =
    mib < 10 || !Number.isInteger(mib) ? mib.toFixed(1) : String(mib);
  return `${text.replace(/\.0$/, "")} MB`;
}

export function formatDuration(start: string, end: string): string | undefined {
  if (isZeroTime(start) || isZeroTime(end)) {
    return undefined;
  }
  const ms = new Date(end).getTime() - new Date(start).getTime();
  if (!Number.isFinite(ms) || ms < 0) {
    return undefined;
  }
  if (ms < 1000) {
    return `${Math.round(ms)}ms`;
  }
  const seconds = ms / 1000;
  if (Number.isInteger(seconds)) {
    return `${seconds}s`;
  }
  return `${seconds.toFixed(1)}s`;
}

export function replayableUntil(createdAt: string): string | undefined {
  const date = new Date(createdAt);
  if (Number.isNaN(date.getTime())) {
    return undefined;
  }
  return new Date(date.getTime() + RETENTION_MS).toISOString();
}

/** True while the event is inside the fixed 7-day retention window, so it
 * can still be replayed. */
export function isWithinRetention(
  createdAt: string,
  now: number = Date.now(),
): boolean {
  const until = replayableUntil(createdAt);
  return until !== undefined && Date.parse(until) > now;
}

/** Short relative time such as "just now", "5m ago" or "3d ago". Falls back
 * to the input when it is not a date; a future time reads "just now". */
export function formatRelative(
  value: string,
  now: number = Date.now(),
): string {
  const then = Date.parse(value);
  if (Number.isNaN(then)) {
    return value;
  }
  const seconds = Math.floor((now - then) / 1000);
  if (seconds < 60) {
    return "just now";
  }
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) {
    return `${minutes}m ago`;
  }
  const hours = Math.floor(minutes / 60);
  if (hours < 24) {
    return `${hours}h ago`;
  }
  return `${Math.floor(hours / 24)}d ago`;
}
