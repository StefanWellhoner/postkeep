export type TextInputSize = "small" | "medium" | "large";

export type TextInputProps = Omit<
  React.ComponentPropsWithRef<"input">,
  "size"
> & {
  label?: string;
  error?: string;
  size?: TextInputSize;
  type?: "text" | "email" | "password" | "search" | "url" | "tel";
};
