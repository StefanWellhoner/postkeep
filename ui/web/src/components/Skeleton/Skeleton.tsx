import type { CSSProperties } from "react";
import { classNames } from "../../lib/classNames";
import "./Skeleton.css";
import type { SkeletonProps } from "./Skeleton.types";

function toSize(value: number | string | undefined) {
  if (value === undefined) return undefined;
  return typeof value === "number" ? `${value}px` : value;
}

function Skeleton({
  variant = "text",
  width,
  height,
  label,
  className,
  style,
  ...props
}: SkeletonProps) {
  const classes = classNames(
    "skeleton",
    `skeleton--variant-${variant}`,
    className,
  );
  const sized: CSSProperties = { ...style };

  if (variant === "circular") {
    const circle = toSize(width ?? height);
    if (circle !== undefined) {
      sized.width = circle;
      sized.height = circle;
    }
  } else {
    const nextWidth = toSize(width);
    const nextHeight = toSize(height);
    if (nextWidth !== undefined) sized.width = nextWidth;
    if (nextHeight !== undefined) sized.height = nextHeight;
  }

  return (
    <div
      {...props}
      className={classes}
      style={sized}
      role={label ? "status" : props.role}
      aria-live={label ? "polite" : props["aria-live"]}
      aria-busy={label ? true : props["aria-busy"]}
      aria-hidden={label ? undefined : true}
    >
      {label ? <span className="skeleton__label">{label}</span> : null}
      <span className="skeleton__shape" />
    </div>
  );
}

export default Skeleton;
