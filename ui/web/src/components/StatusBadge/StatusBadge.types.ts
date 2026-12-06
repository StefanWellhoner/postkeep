export type StatusBadgeColor =
  | "neutral"
  | "info"
  | "accent"
  | "warning"
  | "success"
  | "danger"
  | "paused"
  | "replay";

export type StatusBadgeVariant = "soft" | "outline";

export type StatusBadgeIcon = "dot" | "pause" | "none";

export type StatusBadgeProps = React.ComponentPropsWithRef<"span"> & {
  children: React.ReactNode;
  color?: StatusBadgeColor;
  variant?: StatusBadgeVariant;
  icon?: StatusBadgeIcon;
};
