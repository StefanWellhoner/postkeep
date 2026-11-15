export const replayCopy = {
  button: "Replay event",
  pending: "Replaying…",
  confirmTitle: "Replay this event?",
  cancel: "Cancel",
  outsideRetention:
    "This event is outside the 7-day retention window and can’t be replayed.",
  successTitle: "Replay started",
  noMatchTitle: "Nothing to replay",
  noMatch: "No routing rule matches this event now, so no jobs were created.",
  failedTitle: "Replay failed",
  missing: "Event not found. It may have been purged.",
  network: "Couldn’t reach the API. The event was not replayed.",
} as const;

export function replaySuccessMessage(jobCount: number): string {
  return `${jobCount} new job${jobCount === 1 ? "" : "s"} created from the current routing rules. The original run is unchanged.`;
}
