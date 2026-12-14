import { formatCount } from "../../lib/format";

export const bulkReplayCopy = {
  button: "Replay matching",
  title: "Replay matching events?",
  counting: "Counting matching events…",
  cancel: "Cancel",
  noMatch: "No events match these filters, so there is nothing to replay.",
  overLimitTitle: "Too many events for one replay",
  explain:
    "Each event runs through the current routing rules and gets fresh jobs. Earlier jobs and attempts stay untouched.",
  countFailed: "Couldn’t count the matching events.",
  successTitle: "Bulk replay done",
  failedTitle: "Bulk replay failed",
  /** Dry run only: a dry run changes nothing. */
  network: "Couldn’t reach the API. Nothing was replayed.",
  /** Confirmed run: it is detached from the connection and may go on. */
  runNetwork:
    "Lost contact with postkeepd. The replay may still be running or may have partly completed. Check Jobs before you replay again.",
  alreadyRunning:
    "Another bulk replay is already running. Wait for it to finish, then try again.",
} as const;

function events(n: number): string {
  return `${formatCount(n)} event${n === 1 ? "" : "s"}`;
}

/** "This will replay 1,240 events." */
export function willReplay(matched: number): string {
  return `This will replay ${events(matched)}.`;
}

export function confirmLabel(matched: number): string {
  return `Replay ${events(matched)}`;
}

export function replayingLabel(matched: number): string {
  return `Replaying ${events(matched)}…`;
}

export function overLimit(matched: number, max: number): string {
  return `These filters match ${events(matched)}, more than the limit of ${formatCount(max)} per replay. Narrow the filters and try again.`;
}

export function bulkReplaySuccess(
  replayed: number,
  jobs: number,
  skipped: number,
): string {
  const parts = [
    `Replayed ${events(replayed)} and created ${formatCount(jobs)} new job${jobs === 1 ? "" : "s"}.`,
  ];
  if (skipped > 0) {
    parts.push(`${events(skipped)} purged before replay were skipped.`);
  }
  parts.push("Earlier jobs are unchanged.");
  return parts.join(" ");
}
