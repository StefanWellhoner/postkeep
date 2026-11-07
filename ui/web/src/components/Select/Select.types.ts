export type SelectOption = {
  value: string;
  label: string;
  disabled?: boolean;
};

export type SelectSize = "small" | "medium" | "large";

export type SelectProps = Omit<
  React.ComponentPropsWithRef<"select">,
  "size" | "multiple"
> & {
  label?: string;
  error?: string;
  placeholder?: string;
  size?: SelectSize;
  options?: SelectOption[];
};
