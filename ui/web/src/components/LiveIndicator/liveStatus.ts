import { POLL_INTERVAL_MS } from "../../api/query";
import type { LiveStatus } from "./LiveIndicator.types";

const labels: Record<Exclude<LiveStatus, "live">, string> = {
  reconnecting: "Reconnecting…",
  offline: "Offline",
  loading: "Connecting…",
};

export function liveLabel(status: LiveStatus): string {
  if (status === "live") {
    return `Live · ${POLL_INTERVAL_MS / 1000}s`;
  }
  return labels[status];
}

export function liveStatusFromQuery(query: {
  isPending: boolean;
  isError: boolean;
  isFetching: boolean;
  isSuccess: boolean;
}): LiveStatus {
  if (query.isError && query.isFetching) return "reconnecting";
  if (query.isError) return "offline";
  if (query.isSuccess) return "live";
  return "loading";
}
