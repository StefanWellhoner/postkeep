export type FlexDirection = "row" | "column";

export type FlexAlign = "start" | "center" | "end" | "stretch";

export type FlexJustify = "start" | "center" | "end" | "between" | "stretch";

export type FlexGap = "very-small" | "small" | "medium" | "large";

export type FlexProps = React.ComponentPropsWithRef<"div"> & {
  direction?: FlexDirection;
  align?: FlexAlign;
  justify?: FlexJustify;
  gap?: FlexGap;
  wrap?: boolean;
  width?: React.CSSProperties["width"];
};
