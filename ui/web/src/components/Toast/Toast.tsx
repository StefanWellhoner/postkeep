import { useId } from "react";
import { classNames } from "../../lib/classNames";
import "./Toast.css";
import type { ToastProps } from "./Toast.types";

function Toast({
  title,
  children,
  color = "neutral",
  action,
  className,
  ...props
}: ToastProps) {
  const titleId = useId();
  const classes = classNames("toast", `toast--color-${color}`, className);

  return (
    <div
      {...props}
      role={props.role ?? "status"}
      aria-labelledby={
        props["aria-labelledby"] ?? (props["aria-label"] ? undefined : titleId)
      }
      className={classes}
    >
      <span className="toast__dot" aria-hidden="true" />
      <div className="toast__body">
        <p id={titleId} className="toast__title">
          {title}
        </p>
        {children ? <div className="toast__message">{children}</div> : null}
      </div>
      {action ? <div className="toast__action">{action}</div> : null}
    </div>
  );
}

export default Toast;
