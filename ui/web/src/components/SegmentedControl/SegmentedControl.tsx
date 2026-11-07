import { useId, useState } from "react";
import type { KeyboardEvent } from "react";
import { classNames } from "../../lib/classNames";
import "./SegmentedControl.css";
import type {
  SegmentedControlOption,
  SegmentedControlProps,
} from "./SegmentedControl.types";

const warnings = new Set<string>();

function warnOnce(message: string) {
  if (!import.meta.env.DEV || warnings.has(message)) return;
  warnings.add(message);
  console.warn(message);
}

function nextIndex(
  key: string,
  index: number,
  count: number,
  rtl: boolean,
) {
  const forwardKey = rtl ? "ArrowLeft" : "ArrowRight";
  const backwardKey = rtl ? "ArrowRight" : "ArrowLeft";

  if (key === forwardKey || key === "ArrowDown") return (index + 1) % count;
  if (key === backwardKey || key === "ArrowUp") {
    return (index - 1 + count) % count;
  }
  if (key === "Home") return 0;
  if (key === "End") return count - 1;
  return null;
}

function tabStopValue(
  options: readonly SegmentedControlOption[],
  value: string | undefined,
) {
  const selected = options.find(
    (option) => option.value === value && !option.disabled,
  );
  if (selected) return selected.value;
  return options.find((option) => !option.disabled)?.value;
}

function SegmentedControl({
  options,
  value: valueProp,
  defaultValue,
  onValueChange,
  disabled = false,
  className,
  id,
  ...props
}: SegmentedControlProps) {
  const generatedId = useId();
  const isControlled = valueProp !== undefined;
  const [uncontrolledValue, setUncontrolledValue] = useState(defaultValue);
  const value = isControlled ? valueProp : uncontrolledValue;
  const stop = disabled ? undefined : tabStopValue(options, value);

  if (
    import.meta.env.DEV &&
    !props["aria-label"] &&
    !props["aria-labelledby"]
  ) {
    warnOnce("SegmentedControl needs aria-label or aria-labelledby.");
  }

  const seen = new Set<string>();
  for (const option of options) {
    if (seen.has(option.value)) {
      warnOnce(
        `SegmentedControl option value "${option.value}" is used more than once.`,
      );
      break;
    }
    seen.add(option.value);
  }

  function select(next: string) {
    if (next === value) return;
    if (!isControlled) setUncontrolledValue(next);
    onValueChange?.(next);
  }

  function onKeyDown(event: KeyboardEvent<HTMLButtonElement>) {
    if (event.altKey || event.ctrlKey || event.metaKey) return;

    const group = event.currentTarget.parentElement;
    if (!group) return;

    const radios = [
      ...group.querySelectorAll<HTMLButtonElement>(
        "[role='radio']:not(:disabled)",
      ),
    ];
    const index = radios.indexOf(event.currentTarget);
    if (index < 0 || radios.length === 0) return;

    const rtl = getComputedStyle(group).direction === "rtl";
    const target = nextIndex(event.key, index, radios.length, rtl);
    if (target === null) return;

    event.preventDefault();
    const radio = radios[target];
    radio?.focus();
    if (radio?.dataset.value) select(radio.dataset.value);
  }

  return (
    <div
      {...props}
      id={id ?? generatedId}
      role="radiogroup"
      className={classNames("segmented-control", className)}
    >
      {options.map((option) => {
        const selected = option.value === value;
        const isDisabled = disabled || Boolean(option.disabled);

        return (
          <button
            key={option.value}
            type="button"
            role="radio"
            className="segmented-control__option"
            aria-checked={selected}
            data-value={option.value}
            disabled={isDisabled}
            tabIndex={!isDisabled && option.value === stop ? 0 : -1}
            onClick={() => select(option.value)}
            onKeyDown={onKeyDown}
          >
            {option.icon ? (
              <span className="segmented-control__icon" aria-hidden="true">
                {option.icon}
              </span>
            ) : null}
            {option.label}
          </button>
        );
      })}
    </div>
  );
}

export default SegmentedControl;
