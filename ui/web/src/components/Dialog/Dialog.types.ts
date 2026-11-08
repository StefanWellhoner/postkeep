export type DialogSize = "small" | "medium" | "large";

export type DialogProps = Omit<
  React.ComponentPropsWithRef<"dialog">,
  "open" | "title"
> & {
  open: boolean;
  onClose: () => void;
  title: React.ReactNode;
  size?: DialogSize;
};
