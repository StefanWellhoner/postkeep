import { classNames } from "../../lib/classNames";
import "./Flex.css";
import type { FlexProps } from "./Flex.types";

function Flex({
  direction = "row",
  align = "stretch",
  justify = "start",
  gap = "medium",
  wrap = false,
  width,
  className,
  style,
  ...props
}: FlexProps) {
  const classes = classNames(
    "flex",
    `flex--direction-${direction}`,
    `flex--align-${align}`,
    `flex--justify-${justify}`,
    `flex--wrap-${wrap ? "wrap" : "nowrap"}`,
    `flex--gap-${gap}`,
    className,
  );

  return (
    <div
      {...props}
      className={classes}
      style={width === undefined ? style : { ...style, width }}
    />
  );
}

export default Flex;
