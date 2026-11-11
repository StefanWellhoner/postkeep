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
