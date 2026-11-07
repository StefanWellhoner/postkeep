export type ToastColor =
  | "neutral"
  | "info"
  | "accent"
  | "warning"
  | "success"
  | "danger";

export type ToastProps = Omit<
  React.ComponentPropsWithRef<"div">,
  "title"
> & {
  title: React.ReactNode;
  color?: ToastColor;
  action?: React.ReactNode;
};

export type ToastPosition =
  | "top"
  | "top-left"
  | "top-right"
  | "bottom"
  | "bottom-left"
  | "bottom-right"
  | "left"
  | "right";

export type ToastAction =
  | React.ReactNode
  | ((dismiss: () => void) => React.ReactNode);

export type PushToastInput = {
  title: React.ReactNode;
  message?: React.ReactNode;
  color?: ToastColor;
  action?: ToastAction;
  onDismiss?: () => void;
  /** Milliseconds before the toast closes. `null` or `0` keeps it until dismissed. */
  duration?: number | null;
  position?: ToastPosition;
  role?: "status" | "alert";
};

export type ToastControls = {
  pushToast: (toast: PushToastInput) => string;
  dismissToast: (id: string) => void;
  clearToasts: () => void;
};

export type ToastProviderProps = {
  children: React.ReactNode;
  position?: ToastPosition;
  /** Default auto-dismiss time in milliseconds. `null` or `0` disables it. */
  duration?: number | null;
};
