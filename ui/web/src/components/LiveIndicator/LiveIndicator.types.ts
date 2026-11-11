export type LiveStatus = "live" | "reconnecting" | "offline" | "loading";

export type LiveIndicatorProps = {
  status?: LiveStatus;
  onRefresh?: () => void;
};
