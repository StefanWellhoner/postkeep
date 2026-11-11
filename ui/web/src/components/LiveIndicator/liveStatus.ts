import type { LiveStatus } from "./LiveIndicator.types";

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
