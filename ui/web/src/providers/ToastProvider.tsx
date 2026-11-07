import { useCallback, useEffect, useMemo, useState } from "react";
import type { FocusEvent, PointerEvent } from "react";
import "./ToastViewport.css";
import Toast from "../components/Toast/Toast";
import type {
  PushToastInput,
  ToastControls,
  ToastPosition,
  ToastProviderProps,
} from "../components/Toast/Toast.types";
import { ToastContext } from "../hooks/useToast";

const positions: ToastPosition[] = [
  "top",
  "top-left",
  "top-right",
  "bottom",
  "bottom-left",
  "bottom-right",
  "left",
  "right",
];

type QueuedToast = {
  id: string;
  title: PushToastInput["title"];
  message?: PushToastInput["message"];
  color?: PushToastInput["color"];
  action?: PushToastInput["action"];
  duration: number | null;
  position: ToastPosition;
  role: "status" | "alert";
};

type RunningTimer = {
  timeoutId: number | null;
  remaining: number;
  startedAt: number;
};

const timers = new Map<string, RunningTimer>();
const dismissCallbacks = new Map<string, () => void>();
let nextToastId = 0;

function createToastId() {
  nextToastId += 1;
  return `toast-${nextToastId}`;
}

function finiteDuration(duration: number | null | undefined) {
  if (duration === null || duration === undefined) return null;
  if (!Number.isFinite(duration) || duration <= 0) return null;
  return duration;
}

function ToastProvider({
  children,
  position = "bottom-right",
  duration = 5000,
}: ToastProviderProps) {
  const [toasts, setToasts] = useState<QueuedToast[]>([]);
  const defaultDuration = finiteDuration(duration);

  const dismissToast = useCallback((id: string) => {
    const timer = timers.get(id);
    if (timer?.timeoutId !== null && timer?.timeoutId !== undefined) {
      window.clearTimeout(timer.timeoutId);
    }
    timers.delete(id);
    const onDismiss = dismissCallbacks.get(id);
    dismissCallbacks.delete(id);
    setToasts((current) => current.filter((toast) => toast.id !== id));
    onDismiss?.();
  }, []);

  const arm = useCallback(
    (id: string, time: number) => {
      const timeoutId = window.setTimeout(() => {
        dismissToast(id);
      }, time);
      timers.set(id, {
        timeoutId,
        remaining: time,
        startedAt: Date.now(),
      });
    },
    [dismissToast],
  );

  const pauseToast = useCallback(
    (id: string) => {
      const timer = timers.get(id);
      if (!timer || timer.timeoutId === null) return;
      window.clearTimeout(timer.timeoutId);
      timer.remaining = Math.max(
        0,
        timer.remaining - (Date.now() - timer.startedAt),
      );
      timer.timeoutId = null;
      if (timer.remaining <= 0) dismissToast(id);
    },
    [dismissToast],
  );

  const resumeToast = useCallback(
    (id: string, hovering: boolean, focusInside: boolean) => {
      if (hovering || focusInside) return;

      const timer = timers.get(id);
      if (!timer || timer.timeoutId !== null) return;
      if (timer.remaining <= 0) {
        dismissToast(id);
        return;
      }
      arm(id, timer.remaining);
    },
    [arm, dismissToast],
  );

  const pushToast = useCallback(
    (input: PushToastInput) => {
      const id = createToastId();
      const toastDuration =
        input.duration === undefined
          ? defaultDuration
          : finiteDuration(input.duration);
      const toast: QueuedToast = {
        id,
        title: input.title,
        message: input.message,
        color: input.color,
        action: input.action,
        duration: toastDuration,
        position: input.position ?? position,
        role: input.role ?? (input.color === "danger" ? "alert" : "status"),
      };
      if (input.onDismiss) dismissCallbacks.set(id, input.onDismiss);
      setToasts((current) => [...current, toast]);
      if (toastDuration !== null) arm(id, toastDuration);
      return id;
    },
    [arm, defaultDuration, position],
  );

  const clearToasts = useCallback(() => {
    for (const timer of timers.values()) {
      if (timer.timeoutId !== null) window.clearTimeout(timer.timeoutId);
    }
    timers.clear();
    const pending = [...dismissCallbacks.values()];
    dismissCallbacks.clear();
    setToasts([]);
    for (const onDismiss of pending) onDismiss();
  }, []);

  useEffect(() => {
    return () => {
      for (const timer of timers.values()) {
        if (timer.timeoutId !== null) window.clearTimeout(timer.timeoutId);
      }
      timers.clear();
      dismissCallbacks.clear();
    };
  }, []);

  const controls = useMemo<ToastControls>(
    () => ({ pushToast, dismissToast, clearToasts }),
    [pushToast, dismissToast, clearToasts],
  );

  return (
    <ToastContext value={controls}>
      {children}
      {positions.map((place) => {
        const visible = toasts.filter((toast) => toast.position === place);
        if (visible.length === 0) return null;

        return (
          <div
            key={place}
            className={`toast-viewport toast-viewport--position-${place}`}
            role="region"
            aria-label="Notifications"
          >
            {visible.map((toast) => (
              <div
                key={toast.id}
                className="toast-viewport__item"
                onPointerEnter={() => pauseToast(toast.id)}
                onPointerLeave={(event: PointerEvent<HTMLDivElement>) => {
                  const focused = document.activeElement;
                  resumeToast(
                    toast.id,
                    false,
                    focused instanceof Node &&
                      event.currentTarget.contains(focused),
                  );
                }}
                onFocus={() => pauseToast(toast.id)}
                onBlur={(event: FocusEvent<HTMLDivElement>) => {
                  const next = event.relatedTarget;
                  resumeToast(
                    toast.id,
                    event.currentTarget.matches(":hover"),
                    next instanceof Node && event.currentTarget.contains(next),
                  );
                }}
              >
                <Toast
                  title={toast.title}
                  color={toast.color}
                  role={toast.role}
                  action={renderAction(toast, () => dismissToast(toast.id))}
                >
                  {toast.message}
                </Toast>
              </div>
            ))}
          </div>
        );
      })}
    </ToastContext>
  );
}

function renderAction(toast: QueuedToast, dismiss: () => void) {
  if (typeof toast.action === "function") return toast.action(dismiss);
  if (toast.action) return toast.action;
  return (
    <button type="button" onClick={dismiss}>
      Dismiss
    </button>
  );
}

export default ToastProvider;
