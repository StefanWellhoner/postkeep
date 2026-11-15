import { useId, useLayoutEffect, useRef } from "react";
import type { Ref } from "react";
import { classNames } from "../../lib/classNames";
import Button from "../Button";
import "./Dialog.css";
import type { DialogProps } from "./Dialog.types";

function assignRef<T>(ref: Ref<T> | undefined, node: T | null) {
  if (typeof ref === "function") ref(node);
  else if (ref) ref.current = node;
}

function Dialog({
  open,
  onClose,
  title,
  size = "medium",
  closeDisabled = false,
  className,
  children,
  ref,
  onCancel,
  onClick,
  ...props
}: DialogProps) {
  const titleId = useId();
  const dialogRef = useRef<HTMLDialogElement>(null);
  const classes = classNames("dialog", `dialog--size-${size}`, className);

  useLayoutEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;

    if (open && !dialog.open) dialog.showModal();
    else if (!open && dialog.open) dialog.close();
  }, [open]);

  return (
    <dialog
      {...props}
      ref={(node) => {
        dialogRef.current = node;
        assignRef(ref, node);
      }}
      className={classes}
      aria-labelledby={props["aria-labelledby"] ?? titleId}
      onCancel={(event) => {
        onCancel?.(event);
        if (event.defaultPrevented) return;
        event.preventDefault();
        onClose();
      }}
      onClick={(event) => {
        onClick?.(event);
        if (event.defaultPrevented) return;
        if (event.target === event.currentTarget) onClose();
      }}
    >
      <div className="dialog__header">
        <h2 id={titleId} className="dialog__title">
          {title}
        </h2>
        <Button
          variant="ghost"
          size="small"
          aria-label="Close"
          disabled={closeDisabled}
          onClick={onClose}
        >
          <svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true">
            <path
              d="M4 4 L12 12 M12 4 L4 12"
              fill="none"
              stroke="currentColor"
              strokeLinecap="round"
              strokeWidth="1.5"
            />
          </svg>
        </Button>
      </div>
      <div className="dialog__body">{children}</div>
    </dialog>
  );
}

export default Dialog;
