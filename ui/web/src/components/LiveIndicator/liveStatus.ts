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
  return query.isSuccess ? "live" : "loading";
}
