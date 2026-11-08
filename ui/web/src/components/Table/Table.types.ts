export type TableSize = "small" | "medium" | "large";

export type TableAlign = "start" | "center" | "end";

export type TableProps = React.ComponentPropsWithRef<"div"> & {
  /** Names the table for assistive technology and is shown above the columns. */
  caption: React.ReactNode;
  size?: TableSize;
  striped?: boolean;
};

export type TableHeaderProps = React.ComponentPropsWithRef<"thead">;

export type TableBodyProps = React.ComponentPropsWithRef<"tbody">;

export type TableFooterProps = React.ComponentPropsWithRef<"tfoot">;

export type TableRowProps = React.ComponentPropsWithRef<"tr">;

export type TableHeadProps = Omit<
  React.ComponentPropsWithRef<"th">,
  "align"
> & {
  align?: TableAlign;
  scope?: "col" | "row" | "colgroup" | "rowgroup";
};

export type TableCellProps = Omit<
  React.ComponentPropsWithRef<"td">,
  "align"
> & {
  align?: TableAlign;
};
