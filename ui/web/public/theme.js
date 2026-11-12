try {
  const root = document.documentElement;
  const theme = localStorage.getItem("postkeep-theme");
  const systemDark = window.matchMedia(
    "(prefers-color-scheme: dark)",
  ).matches;
  if (theme === "light" || theme === "dark") {
    root.dataset.theme = theme;
  } else {
    root.dataset.theme = systemDark ? "dark" : "light";
  }
} catch {
  // Storage can be unavailable in private browsing.
}
