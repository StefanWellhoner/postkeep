export type SegmentedControlOption = {
  value: string;
  label: string;
  icon?: React.ReactNode;
  disabled?: boolean;
};

export type SegmentedControlProps = Omit<
  React.ComponentPropsWithRef<"div">,
  "children" | "defaultValue" | "onChange"
> & {
  options: readonly SegmentedControlOption[];
  value?: string;
  defaultValue?: string;
  onValueChange?: (value: string) => void;
  disabled?: boolean;
};
