import { useId } from "react";
import { classNames } from "../../lib/classNames";
import "./Select.css";
import type { SelectProps } from "./Select.types";

function Select({
  label,
  error,
  placeholder,
  options,
  size = "medium",
  layout = "stacked",
  className,
  id,
  children,
  required,
  value,
  defaultValue,
  ...props
}: SelectProps) {
  const generatedId = useId();
  const selectId = id ?? generatedId;
  const messageId = error ? `${selectId}-message` : undefined;
  const classes = classNames(
    "select",
    `select--size-${size}`,
    layout === "inline" && "select--inline",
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
    console.warn("Select needs a label, aria-label, or aria-labelledby.");
  }

  if (import.meta.env.DEV && !options?.length && !children) {
    console.warn("Select needs options.");
  }

  return (
    <div className={classes}>
      {label ? (
        <label className="select__label" htmlFor={selectId}>
          {label}
          {required ? (
            <span className="select__required" aria-hidden="true">
              *
            </span>
          ) : null}
        </label>
      ) : null}
      <div className="select__field">
        <select
          {...props}
          id={selectId}
          className="select__control"
          required={required}
          aria-invalid={error ? true : props["aria-invalid"]}
          aria-describedby={describedBy}
          aria-errormessage={messageId}
          {...(value !== undefined
            ? { value }
            : {
                defaultValue: defaultValue ?? (placeholder ? "" : undefined),
              })}
        >
          {placeholder ? (
            <option value="" disabled={required}>
              {placeholder}
            </option>
          ) : null}
          {options?.map((option) => (
            <option
              key={option.value}
              value={option.value}
              disabled={option.disabled}
            >
              {option.label}
            </option>
          ))}
          {children}
        </select>
        <svg
          className="select__icon"
          viewBox="0 0 16 16"
          aria-hidden="true"
          focusable="false"
        >
          <path
            d="M4 6.5 8 10.5 12 6.5"
            fill="none"
            stroke="currentColor"
            strokeLinecap="round"
            strokeLinejoin="round"
            strokeWidth="1.5"
          />
        </svg>
      </div>
      {error ? (
        <p
          className="select__message"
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

export default Select;
