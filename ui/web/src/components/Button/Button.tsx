import { classNames } from "../../lib/classNames";
import "./Button.css";
import type { ButtonProps } from "./Button.types";

function isAriaDisabled(value: ButtonProps["aria-disabled"]): boolean {
  return value === true || value === "true";
}

function Button({
  variant = "primary",
  size = "medium",
  className,
  type = "button",
  children,
  onClick,
  ...props
}: ButtonProps) {
  const classes = classNames(
    "button",
    `button--variant-${variant}`,
    `button--size-${size}`,
    className,
  );
  const inert = isAriaDisabled(props["aria-disabled"]);

  if (
    import.meta.env.DEV &&
    !hasAccessibleName(children, props["aria-label"], props["aria-labelledby"])
  ) {
    console.warn("Button needs visible text, aria-label, or aria-labelledby.");
  }

  return (
    <button
      {...props}
      type={type}
      className={classes}
      onClick={(event) => {
        if (inert) {
          event.preventDefault();
          return;
        }
        onClick?.(event);
      }}
    >
      {children}
    </button>
  );
}

function hasAccessibleName(
  children: ButtonProps["children"],
  label: ButtonProps["aria-label"],
  labelledBy: ButtonProps["aria-labelledby"],
) {
  return Boolean(
    label ||
    labelledBy ||
    (children != null && children !== false && children !== ""),
  );
}

export default Button;
