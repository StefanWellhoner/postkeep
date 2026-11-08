import { createContext, useContext } from "react";
import type { ToastControls } from "../components/Toast/Toast.types";

export const ToastContext = createContext<ToastControls | null>(null);

export function useToast() {
  const controls = useContext(ToastContext);
  if (!controls) {
    throw new Error("useToast must be used within ToastProvider.");
  }
  return controls;
}
