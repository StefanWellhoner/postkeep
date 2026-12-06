import type { StatusBadgeColor } from "../../components";
import type { DeadLetterItem } from "../../api/schemas";

export const failureReasonLabels: Record<string, string> = {
  exhausted: "Retries exhausted",
  permanent: "Permanent",
  lease_expired: "Lease expired",
};

export const failureReasonColors: Record<string, StatusBadgeColor> = {
  exhausted: "neutral",
  permanent: "danger",
  lease_expired: "warning",
};

const unknownReasonLabel = "Failed";

/** Known reasons keep their labels; anything else is a neutral "Failed" pill. */
export function failureReasonLabel(reason: string): string {
  return failureReasonLabels[reason] ?? unknownReasonLabel;
}

export function failureReasonColor(reason: string): StatusBadgeColor {
  return failureReasonColors[reason] ?? "neutral";
}

const skipReasonLabels: Record<string, string> = {
  no_longer_failed: "no longer failed",
  not_found: "not found",
};

export function skipReasonLabel(reason: string): string {
  return skipReasonLabels[reason] ?? reason;
}

export const deadLetterCopy = {
  title: "Dead letter",
  intro:
    "Jobs that failed for good: out of retries, a permanent error, or an expired lease. They also show under Failed in Jobs. Re-queue runs them again.",
  bulkHint: "Selection applies to this page only",
  clearSelection: "Clear selection",
  requeue: "Re-queue",
  loadFailedTitle: "Couldn't load dead letters",
  requestFailedTitle: "Couldn't re-queue jobs",
  requestFailedFallback: "Please try again. Your selection was kept.",
  emptyTitle: "No dead jobs",
  emptyBody:
    "Jobs that fail for good — out of retries, a permanent error, or an expired lease — will appear here.",
  viewJobs: "View jobs",
  confirmBody:
    "They'll run again on their original queue with a fresh set of retries. Attempt history stays on each job.",
  cancel: "Cancel",
  pending: "Re-queuing…",
} as const;

export function requeueLabel(count: number): string {
  return count === 1 ? "Re-queue 1 job" : `Re-queue ${count} jobs`;
}

export function confirmTitle(jobs: readonly DeadLetterItem[]): string {
  const [only] = jobs;
  return jobs.length === 1 && only
    ? `Re-queue job ${only.id}?`
    : `Re-queue ${jobs.length} jobs?`;
}

/** What each job will run as next. Re-queue keeps the attempt counter and
 * raises the budget to attempt + original_max_attempts (ADR-0002), so a job
 * that died at 2 of 2 runs next as attempt 3 of 4. */
export function nextRun(job: DeadLetterItem): {
  attempt: number;
  of: number;
} {
  return {
    attempt: job.attempt + 1,
    of: job.attempt + job.original_max_attempts,
  };
}

const maxListedNextRuns = 5;

export function nextRunsNote(jobs: readonly DeadLetterItem[]): string {
  const runs = jobs.map((job) => {
    const run = nextRun(job);
    return `${run.attempt} of ${run.of}`;
  });
  if (jobs.length === 1) {
    return `Next run is attempt ${runs[0]}.`;
  }
  const shown = runs.slice(0, maxListedNextRuns);
  const more = runs.length - shown.length;
  const tail = more > 0 ? ` and ${more} more` : "";
  return `Next runs are attempt ${shown.join(", ")}${tail}.`;
}

export function requeuedTitle(count: number): string {
  return count === 1 ? "1 job re-queued" : `${count} jobs re-queued`;
}

export function requeuedMessage(queues: readonly string[]): string {
  const unique = Array.from(new Set(queues)).sort();
  const where =
    unique.length === 0
      ? "their queues"
      : unique.length === 1
        ? (unique[0] ?? "")
        : `${unique.slice(0, -1).join(", ")} and ${unique[unique.length - 1] ?? ""}`;
  return `Back on ${where} with a fresh set of retries.`;
}

export function partialTitle(requeued: number, skipped: number): string {
  return `${requeued} re-queued, ${skipped} skipped`;
}
