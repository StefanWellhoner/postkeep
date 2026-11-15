export type LiveStatus = "live" | "stale" | "offline" | "loading";

export type LiveIndicatorProps = {
  status?: LiveStatus;
  onRefresh?: () => void;
};
