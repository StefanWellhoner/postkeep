import { classNames } from "../../lib/classNames";
import "./StatusBadge.css";
import type { StatusBadgeProps } from "./StatusBadge.types";

function StatusBadge({
  children,
  color = "neutral",
  variant = "soft",
  icon = "dot",
  className,
  ...props
}: StatusBadgeProps) {
  const classes = classNames(
    "status-badge",
    `status-badge--color-${color}`,
    `status-badge--variant-${variant}`,
    className,
  );

  return (
    <span {...props} className={classes}>
      {icon === "pause" ? (
        <span className="status-badge__pause" aria-hidden="true">
          <span className="status-badge__pause-bar" />
          <span className="status-badge__pause-bar" />
        </span>
      ) : icon === "dot" ? (
        <span className="status-badge__dot" aria-hidden="true" />
      ) : null}
      {children}
    </span>
  );
}

export default StatusBadge;
