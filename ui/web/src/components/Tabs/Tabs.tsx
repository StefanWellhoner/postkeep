import {
  createContext,
  useContext,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import type { KeyboardEvent, Ref, RefObject } from "react";
import { classNames } from "../../lib/classNames";
import "./Tabs.css";
import type {
  TabsActivation,
  TabsContentProps,
  TabsListProps,
  TabsOrientation,
  TabsProps,
  TabsTriggerProps,
} from "./Tabs.types";

type TabsContextValue = {
  baseId: string;
  value: string | undefined;
  fallbackTabStop: string | null;
  orientation: TabsOrientation;
  activation: TabsActivation;
  select: (value: string) => void;
  listRef: RefObject<HTMLDivElement | null>;
};

const TabsContext = createContext<TabsContextValue | null>(null);
const duplicateWarnings = new Set<string>();

function useTabs(component: string) {
  const context = useContext(TabsContext);
  if (!context) {
    throw new Error(`${component} must be used within Tabs.`);
  }
  return context;
}

function encodeId(value: string) {
  return Array.from(value, (character) => {
    const codePoint = character.codePointAt(0);
    return /[A-Za-z0-9_-]/.test(character) || codePoint === undefined
      ? character
      : `_${codePoint.toString(16)}_`;
  }).join("");
}

function triggerId(baseId: string, value: string) {
  return `${baseId}-trigger-${encodeId(value)}`;
}

function panelId(baseId: string, value: string) {
  return `${baseId}-panel-${encodeId(value)}`;
}

function assignRef<T>(ref: Ref<T> | undefined, node: T | null) {
  if (typeof ref === "function") {
    ref(node);
  } else if (ref) {
    ref.current = node;
  }
}

function getNextTabIndex(
  key: string,
  currentIndex: number,
  count: number,
  orientation: TabsOrientation,
  rtl: boolean,
) {
  const nextKey =
    orientation === "vertical" ? "ArrowDown" : rtl ? "ArrowLeft" : "ArrowRight";
  const previousKey =
    orientation === "vertical" ? "ArrowUp" : rtl ? "ArrowRight" : "ArrowLeft";

  if (key === nextKey) return (currentIndex + 1) % count;
  if (key === previousKey) return (currentIndex - 1 + count) % count;
  if (key === "Home") return 0;
  if (key === "End") return count - 1;
  return null;
}

function warnDuplicateTabs(list: HTMLElement) {
  const seen = new Set<string>();
  for (const node of list.querySelectorAll<HTMLElement>("[role='tab']")) {
    const tabValue = node.dataset.value ?? "";
    if (!seen.has(tabValue)) {
      seen.add(tabValue);
      continue;
    }

    const message = `TabsTrigger value "${tabValue}" is used more than once.`;
    if (!duplicateWarnings.has(message)) {
      duplicateWarnings.add(message);
      console.warn(message);
    }
    return;
  }
}

export function Tabs({
  value: valueProp,
  defaultValue,
  onValueChange,
  orientation = "horizontal",
  activation = "automatic",
  className,
  id,
  children,
  ...props
}: TabsProps) {
  const generatedId = useId();
  const baseId = id ?? generatedId;
  const listRef = useRef<HTMLDivElement | null>(null);
  const isControlled = valueProp !== undefined;
  const [uncontrolledValue, setUncontrolledValue] = useState(defaultValue);
  const [fallbackTabStop, setFallbackTabStop] = useState<string | null>(null);
  const value = isControlled ? valueProp : uncontrolledValue;

  function select(next: string) {
    if (next === value) return;
    if (!isControlled) setUncontrolledValue(next);
    onValueChange?.(next);
  }

  useLayoutEffect(() => {
    const list = listRef.current;
    if (!list) return;

    if (import.meta.env.DEV) warnDuplicateTabs(list);

    const enabledValues = Array.from(
      list.querySelectorAll<HTMLButtonElement>("[role='tab']:not(:disabled)"),
    ).map((node) => node.dataset.value ?? "");
    const selectionEnabled =
      value !== undefined && enabledValues.includes(value);

    if (!isControlled && !selectionEnabled && enabledValues[0] !== undefined) {
      setUncontrolledValue(enabledValues[0]);
      return;
    }

    const nextFallback = selectionEnabled ? null : (enabledValues[0] ?? null);
    setFallbackTabStop((current) =>
      current === nextFallback ? current : nextFallback,
    );
  }, [children, isControlled, value]);

  return (
    <TabsContext.Provider
      value={{
        baseId,
        value,
        fallbackTabStop,
        orientation,
        activation,
        select,
        listRef,
      }}
    >
      <div
        {...props}
        id={id}
        className={classNames(
          "tabs",
          `tabs--orientation-${orientation}`,
          className,
        )}
      >
        {children}
      </div>
    </TabsContext.Provider>
  );
}

export function TabsList({
  className,
  ref,
  children,
  ...props
}: TabsListProps) {
  const { orientation, listRef } = useTabs("TabsList");

  if (
    import.meta.env.DEV &&
    !props["aria-label"] &&
    !props["aria-labelledby"]
  ) {
    console.warn("TabsList needs aria-label or aria-labelledby.");
  }

  return (
    <div
      {...props}
      ref={(node) => {
        listRef.current = node;
        assignRef(ref, node);
      }}
      className={classNames("tabs__list", className)}
      role="tablist"
      aria-orientation={orientation}
    >
      {children}
    </div>
  );
}

export function TabsTrigger({
  value,
  className,
  disabled,
  onClick,
  onKeyDown,
  children,
  ...props
}: TabsTriggerProps) {
  const {
    baseId,
    value: selectedValue,
    fallbackTabStop,
    orientation,
    activation,
    select,
  } = useTabs("TabsTrigger");
  const selected = selectedValue === value;
  const isTabStop = disabled
    ? false
    : fallbackTabStop === null
      ? selected
      : fallbackTabStop === value;

  function onTriggerKeyDown(event: KeyboardEvent<HTMLButtonElement>) {
    onKeyDown?.(event);
    if (
      event.defaultPrevented ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey
    ) {
      return;
    }

    if (event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      select(value);
      return;
    }

    const list = event.currentTarget.closest<HTMLElement>("[role='tablist']");
    if (!list) return;

    const tabs = Array.from(
      list.querySelectorAll<HTMLButtonElement>("[role='tab']:not(:disabled)"),
    );
    const currentIndex = tabs.indexOf(event.currentTarget);
    if (currentIndex === -1) return;

    const nextIndex = getNextTabIndex(
      event.key,
      currentIndex,
      tabs.length,
      orientation,
      getComputedStyle(list).direction === "rtl",
    );
    if (nextIndex === null) return;

    event.preventDefault();
    const nextTab = tabs[nextIndex];
    if (!nextTab || nextTab === event.currentTarget) return;

    nextTab.focus();
    if (activation === "automatic") {
      const nextValue = nextTab.dataset.value;
      if (nextValue !== undefined) select(nextValue);
    }
  }

  return (
    <button
      {...props}
      type="button"
      className={classNames("tabs__trigger", className)}
      id={triggerId(baseId, value)}
      role="tab"
      aria-selected={selected}
      aria-controls={panelId(baseId, value)}
      tabIndex={isTabStop ? 0 : -1}
      disabled={disabled}
      data-value={value}
      onClick={(event) => {
        onClick?.(event);
        if (!event.defaultPrevented && !disabled) select(value);
      }}
      onKeyDown={onTriggerKeyDown}
    >
      {children}
    </button>
  );
}

export function TabsContent({
  value,
  className,
  children,
  ...props
}: TabsContentProps) {
  const { baseId, value: selectedValue } = useTabs("TabsContent");
  const selected = selectedValue === value;

  return (
    <div
      {...props}
      className={classNames("tabs__content", className)}
      id={panelId(baseId, value)}
      role="tabpanel"
      aria-labelledby={triggerId(baseId, value)}
      hidden={!selected}
      tabIndex={selected ? 0 : undefined}
    >
      {children}
    </div>
  );
}
