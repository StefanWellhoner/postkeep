import { POLL_INTERVAL_MS } from "../../api/query";
import type { LiveStatus } from "./LiveIndicator.types";

const POLL_SECONDS = POLL_INTERVAL_MS / 1000;

const labels: Record<Exclude<LiveStatus, "live">, string> = {
  stale: "Stale · retrying",
  offline: "Offline",
  loading: "Connecting…",
};

const spokenLabels: Record<Exclude<LiveStatus, "live">, string> = {
  stale: "Stale, retrying",
  offline: "Offline",
  loading: "Connecting",
};

export function liveLabel(status: LiveStatus): string {
  if (status === "live") {
    return `Live · ${POLL_SECONDS}s`;
  }
  return labels[status];
}

/** The chip label as a screen reader should say it (PK-44 pack). */
export function liveSpokenLabel(status: LiveStatus): string {
  if (status === "live") {
    return `Live, ${POLL_SECONDS} second${POLL_SECONDS === 1 ? "" : "s"}`;
  }
  return spokenLabels[status];
}

/**
 * Derives the chip state from a polled query (PK-44). The chip leaves Live on
 * the first failed poll, before TanStack's retry has finished: with data on
 * screen it reads Stale · retrying; with nothing cached it reads Offline. The
 * next successful poll resets failureCount and returns it to Live.
 */
export function liveStatusFromQuery(query: {
  data?: unknown;
  isError: boolean;
  failureCount: number;
  isSuccess: boolean;
}): LiveStatus {
  const failing = query.isError || query.failureCount > 0;
  if (query.data !== undefined) {
    return failing ? "stale" : "live";
  }
  if (failing) return "offline";
  // PK-91: stay Live on first load (no "Connecting…"). The PK-40 loading
  // export keeps the Live chip while the page skeleton is on screen.
  return "live";
}

export type LiveQueryLike = {
  data?: unknown;
  isError: boolean;
  failureCount: number;
  isSuccess: boolean;
};

export function isPollFailing(query: {
  isError: boolean;
  failureCount: number;
}): boolean {
  return query.isError || query.failureCount > 0;
}

/** Combine the active page's queries with any other failed polled query. */
export function liveStatusFromQueries(queries: LiveQueryLike[]): LiveStatus {
  if (queries.length === 0) return "live";
  const failing = queries.some(isPollFailing);
  const hasData = queries.some((query) => query.data !== undefined);
  if (failing) return hasData ? "stale" : "offline";
  return "live";
}

/**
 * Page-query failures win for the first-load error case: hide the chip while
 * the error banner shows (no cached data). With cached data, the chip reads
 * Stale · retrying in sync with the stale banner. Counts (or any other
 * failed poll) can still flip the chip to Stale / Offline when the page
 * query itself is healthy.
 */
export function resolvePageLive(
  pageQueries: LiveQueryLike[],
  counts: LiveQueryLike,
): { status: LiveStatus; hideChip: boolean } {
  const pageFailing = pageQueries.some(isPollFailing);
  const pageHasData = pageQueries.some((query) => query.data !== undefined);
  if (pageQueries.length > 0 && pageFailing && !pageHasData) {
    return { status: "offline", hideChip: true };
  }
  const status = liveStatusFromQueries(
    pageQueries.length > 0 ? [...pageQueries, counts] : [counts],
  );
  return { status, hideChip: status === "offline" };
}
