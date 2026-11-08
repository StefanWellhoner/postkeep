export type CardSize = "small" | "medium" | "large";

export type CardProps = Omit<React.ComponentPropsWithRef<"div">, "title"> & {
  title?: React.ReactNode;
  actions?: React.ReactNode;
  size?: CardSize;
};
