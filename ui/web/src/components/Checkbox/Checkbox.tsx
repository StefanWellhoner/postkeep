import { useEffect, useRef } from "react";
import type { Ref } from "react";
import { classNames } from "../../lib/classNames";
import "./Checkbox.css";
import type { CheckboxProps } from "./Checkbox.types";

function assignRef<T>(ref: Ref<T> | undefined, node: T | null) {
  if (typeof ref === "function") ref(node);
  else if (ref) ref.current = node;
}

function Checkbox({
  label,
  indeterminate = false,
  className,
  ref,
  ...props
}: CheckboxProps) {
  const inputRef = useRef<HTMLInputElement>(null);

  // `indeterminate` is a DOM property with no HTML attribute.
  useEffect(() => {
    if (inputRef.current) inputRef.current.indeterminate = indeterminate;
  }, [indeterminate]);

  const input = (
    <input
      {...props}
      ref={(node) => {
        inputRef.current = node;
        assignRef(ref, node);
      }}
      type="checkbox"
      className={classNames("checkbox__input", !label && className)}
    />
  );

  if (!label) return input;
  return (
    <label className={classNames("checkbox", className)}>
      {input}
      <span className="checkbox__label">{label}</span>
    </label>
  );
}

export default Checkbox;
