export type ButtonVariant = "primary" | "secondary" | "ghost" | "danger";

export type ButtonSize = "small" | "medium" | "large";

export type ButtonProps = React.ComponentPropsWithRef<"button"> & {
  variant?: ButtonVariant;
  size?: ButtonSize;
};
