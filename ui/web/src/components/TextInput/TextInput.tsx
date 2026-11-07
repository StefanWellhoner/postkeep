import { useId } from "react";
import { classNames } from "../../lib/classNames";
import "./TextInput.css";
import type { TextInputProps } from "./TextInput.types";

function TextInput({
  label,
  error,
  size = "medium",
  className,
  id,
  type = "text",
  ...props
}: TextInputProps) {
  const generatedId = useId();
  const inputId = id ?? generatedId;
  const messageId = error ? `${inputId}-message` : undefined;
  const classes = classNames(
    "text-input",
    `text-input--size-${size}`,
    className,
  );
  const describedBy =
    [props["aria-describedby"], messageId].filter(Boolean).join(" ") ||
    undefined;

  if (
    import.meta.env.DEV &&
    !label &&
    !props["aria-label"] &&
    !props["aria-labelledby"]
  ) {
    console.warn("TextInput needs a label, aria-label, or aria-labelledby.");
  }

  return (
    <div className={classes}>
      {label ? (
        <label className="text-input__label" htmlFor={inputId}>
          {label}
          {props.required ? (
            <span className="text-input__required" aria-hidden="true">
              *
            </span>
          ) : null}
        </label>
      ) : null}
      <input
        {...props}
        id={inputId}
        type={type}
        className="text-input__control"
        aria-invalid={error ? true : props["aria-invalid"]}
        aria-describedby={describedBy}
        aria-errormessage={messageId}
      />
      {error ? (
        <p
          className="text-input__message"
          id={messageId}
          aria-live="polite"
          aria-atomic="true"
        >
          {error}
        </p>
      ) : null}
    </div>
  );
}

export default TextInput;
