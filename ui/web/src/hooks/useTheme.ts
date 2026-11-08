import { useSyncExternalStore } from "react";

const storageKey = "postkeep-theme";
const query = "(prefers-color-scheme: dark)";

export type Theme = "light" | "dark";
export type ThemePreference = Theme | "system";

let preference: ThemePreference = "system";
const listeners = new Set<() => void>();

function isPreference(value: string | null): value is ThemePreference {
  return value === "light" || value === "dark" || value === "system";
}

let systemMedia: MediaQueryList | null = null;

function systemMediaQuery(): MediaQueryList {
  if (systemMedia) return systemMedia;

  systemMedia = window.matchMedia(query);
  return systemMedia;
}

function systemTheme(): Theme {
  return systemMediaQuery().matches ? "dark" : "light";
}

function currentTheme(): Theme {
  return preference === "system" ? systemTheme() : preference;
}

function currentPreference(): ThemePreference {
  return preference;
}

function applyTheme(theme: Theme) {
  const root = document.documentElement;
  root.dataset.theme = theme;
}

function notify() {
  for (const listener of listeners) listener();
}

function readStoredTheme() {
  try {
    const stored = localStorage.getItem(storageKey);
    return isPreference(stored) ? stored : null;
  } catch {
    return null;
  }
}

function writeStoredTheme(theme: ThemePreference) {
  try {
    localStorage.setItem(storageKey, theme);
  } catch {
    // Storage can be unavailable in private browsing.
  }
}

function applyPreference() {
  applyTheme(preference === "system" ? systemTheme() : preference);
}

function syncSystemTheme() {
  if (preference !== "system") return;
  applyPreference();
  notify();
}

export function setTheme(theme: ThemePreference) {
  preference = theme;
  writeStoredTheme(theme);
  applyPreference();
  notify();
}

export function toggleTheme() {
  setTheme(currentTheme() === "dark" ? "light" : "dark");
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => {
    listeners.delete(listener);
  };
}

if (typeof document !== "undefined") {
  preference = readStoredTheme() ?? "system";
  applyPreference();

  const media = systemMediaQuery();
  media.addEventListener("change", (event) => {
    if (preference !== "system") return;
    applyTheme(event.matches ? "dark" : "light");
    notify();
  });
  document.addEventListener("visibilitychange", () => {
    if (document.visibilityState === "visible") syncSystemTheme();
  });
  window.addEventListener("focus", syncSystemTheme);
}

function serverTheme(): Theme {
  return "light";
}

function serverPreference(): ThemePreference {
  return "system";
}

export function useTheme() {
  const theme = useSyncExternalStore(subscribe, currentTheme, serverTheme);
  const preference = useSyncExternalStore(
    subscribe,
    currentPreference,
    serverPreference,
  );

  return { theme, preference, setTheme, toggleTheme };
}
