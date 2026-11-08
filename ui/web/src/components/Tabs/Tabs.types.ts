export type TabsOrientation = "horizontal" | "vertical";

export type TabsActivation = "automatic" | "manual";

export type TabsProps = React.ComponentPropsWithRef<"div"> & {
  /** Selected tab. Pair with `onValueChange` to control the tabs. */
  value?: string;
  /** Tab selected on the first render when `value` is not set. */
  defaultValue?: string;
  /** Called with the next value when the selected tab changes. */
  onValueChange?: (value: string) => void;
  /** Axis used by the arrow keys. Defaults to horizontal. */
  orientation?: TabsOrientation;
  /**
   * `automatic` selects a tab as arrow keys move focus.
   * `manual` moves focus only; Enter or Space selects the focused tab.
   */
  activation?: TabsActivation;
};

export type TabsListProps = React.ComponentPropsWithRef<"div">;

export type TabsTriggerProps = Omit<
  React.ComponentPropsWithRef<"button">,
  "value"
> & {
  value: string;
};

export type TabsContentProps = React.ComponentPropsWithRef<"div"> & {
  value: string;
};
