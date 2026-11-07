export type SkeletonVariant = "text" | "circular" | "rectangular";

export type SkeletonProps = Omit<
  React.ComponentPropsWithRef<"div">,
  "children"
> & {
  variant?: SkeletonVariant;
  width?: number | string;
  height?: number | string;
  /** Announced once while this placeholder is shown. Leave unset when a parent already describes the loading state. */
  label?: string;
};
