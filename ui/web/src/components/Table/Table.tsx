import { useId } from "react";
import { classNames } from "../../lib/classNames";
import "./Table.css";
import type {
  TableAlign,
  TableBodyProps,
  TableCellProps,
  TableFooterProps,
  TableHeadProps,
  TableHeaderProps,
  TableProps,
  TableRowProps,
} from "./Table.types";

function alignClass(element: "table__head" | "table__cell", align: TableAlign) {
  return align === "start" ? false : `${element}--align-${align}`;
}

export function Table({
  caption,
  size = "medium",
  striped = false,
  className,
  children,
  ...props
}: TableProps) {
  const captionId = useId();

  if (import.meta.env.DEV && (caption == null || caption === "")) {
    console.warn("Table needs a caption.");
  }

  return (
    <div
      {...props}
      className={classNames(
        "table",
        `table--size-${size}`,
        striped && "table--striped",
        className,
      )}
    >
      <div
        className="table__scroll"
        role="region"
        aria-labelledby={captionId}
        tabIndex={0}
      >
        <table className="table__element">
          <caption id={captionId} className="table__caption">
            {caption}
          </caption>
          {children}
        </table>
      </div>
    </div>
  );
}

export function TableHeader({ className, ...props }: TableHeaderProps) {
  return (
    <thead
      {...props}
      className={classNames("table__header", className)}
    />
  );
}

export function TableBody({ className, ...props }: TableBodyProps) {
  return (
    <tbody {...props} className={classNames("table__body", className)} />
  );
}

export function TableFooter({ className, ...props }: TableFooterProps) {
  return (
    <tfoot
      {...props}
      className={classNames("table__footer", className)}
    />
  );
}

export function TableRow({ className, ...props }: TableRowProps) {
  return <tr {...props} className={classNames("table__row", className)} />;
}

export function TableHead({
  align = "start",
  scope = "col",
  className,
  ...props
}: TableHeadProps) {
  return (
    <th
      {...props}
      scope={scope}
      className={classNames(
        "table__head",
        alignClass("table__head", align),
        className,
      )}
    />
  );
}

export function TableCell({
  align = "start",
  className,
  ...props
}: TableCellProps) {
  return (
    <td
      {...props}
      className={classNames(
        "table__cell",
        alignClass("table__cell", align),
        className,
      )}
    />
  );
}
