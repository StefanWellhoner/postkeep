import type { StatusBadgeColor } from "../components";
import type { DisplayState, EventOutcome } from "../api/schemas";

export const eventOutcomeLabels: Record<EventOutcome, string> = {
  no_rule_matched: "No rule matched",
  jobs_pending: "Jobs pending",
  all_succeeded: "All succeeded",
  some_failed: "Some failed",
  cancelled: "Cancelled",
};

export const eventOutcomeColors: Record<EventOutcome, StatusBadgeColor> = {
  no_rule_matched: "neutral",
  jobs_pending: "info",
  all_succeeded: "success",
  some_failed: "danger",
  cancelled: "neutral",
};

export const displayStateLabels: Record<DisplayState, string> = {
  scheduled: "Scheduled",
  available: "Available",
  running: "Running",
  retrying: "Retrying",
  completed: "Completed",
  failed: "Failed",
  cancelled: "Cancelled",
};

export const displayStateColors: Record<DisplayState, StatusBadgeColor> = {
  scheduled: "neutral",
  available: "info",
  running: "info",
  retrying: "warning",
  completed: "success",
  failed: "danger",
  cancelled: "neutral",
};

export const jobFilterStates = [
  "scheduled",
  "available",
  "running",
  "retrying",
  "completed",
  "failed",
  "cancelled",
] as const satisfies readonly DisplayState[];
