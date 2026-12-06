export type CheckboxProps = Omit<
  React.ComponentPropsWithRef<"input">,
  "type" | "children"
> & {
  /** Visible label. Without it, pass `aria-label`. */
  label?: React.ReactNode;
  /** Mixed state, for a select-all box when only some rows are checked. */
  indeterminate?: boolean;
};
