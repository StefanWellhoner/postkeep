import type {
  EventTimeline,
  JobState,
  TimelineAttempt,
  TimelineEvent,
  TimelineJob,
  TimelineJobInfo,
  TimelineMatch,
} from "../../api/schemas";

export type TimelineRow =
  | { type: "arrival"; at: string; event: TimelineEvent }
  | { type: "matches"; at: string; matches: TimelineMatch[] }
  | { type: "job"; at: string; job: TimelineJobInfo }
  | {
      type: "attempt";
      at: string;
      attempt: TimelineAttempt;
      job: TimelineJobInfo | undefined;
    }
  | { type: "final"; at: string; job: TimelineJobInfo; currentState: JobState }
  | { type: "queued"; at: string; job: TimelineJobInfo };

const terminalStates = new Set<JobState>(["completed", "failed", "cancelled"]);

export function isTerminalJobState(state: JobState): boolean {
  return terminalStates.has(state);
}

export function rowsFromTimeline(timeline: EventTimeline): TimelineRow[] {
  const jobs = new Map(timeline.jobs.map((job) => [job.id, job]));
  const rows: TimelineRow[] = [];
  const entries = timeline.entries;
  let index = 0;

  while (index < entries.length) {
    const entry = entries[index];

    if (entry.kind === "arrival" && entry.event) {
      rows.push({ type: "arrival", at: entry.at, event: entry.event });
      index += 1;
      continue;
    }

    if (entry.kind === "match" && entry.match) {
      const matches = [entry.match];
      const at = entry.at;
      index += 1;
      while (index < entries.length) {
        const next = entries[index];
        if (next.kind !== "match" || !next.match) {
          break;
        }
        matches.push(next.match);
        index += 1;
      }
      rows.push({ type: "matches", at, matches });
      continue;
    }

    if (entry.kind === "job" && entry.job) {
      const job = jobs.get(entry.job.id) ?? entry.job;
      rows.push({ type: "job", at: entry.at, job });
      const next = entries[index + 1];
      const hasAttempts =
        next?.kind === "attempt" && next.attempt?.job_id === job.id;
      if (!hasAttempts && isTerminalJobState(job.state)) {
        rows.push({
          type: "final",
          at: job.updated_at,
          job,
          currentState: job.state,
        });
      }
      index += 1;
      continue;
    }

    if (entry.kind === "attempt" && entry.attempt) {
      const job = jobs.get(entry.attempt.job_id);
      rows.push({
        type: "attempt",
        at: entry.at,
        attempt: entry.attempt,
        job,
      });
      const next = entries[index + 1];
      const isLastForJob =
        next?.kind !== "attempt" ||
        next.attempt?.job_id !== entry.attempt.job_id;
      if (isLastForJob && job && isTerminalJobState(job.state)) {
        rows.push({
          type: "final",
          at: job.updated_at,
          job,
          currentState: job.state,
        });
      }
      index += 1;
      continue;
    }

    index += 1;
  }

  return appendManualRetryRows(rows, timeline.jobs);
}

function attemptFailed(attempt: TimelineAttempt): boolean {
  if (attempt.error) {
    return true;
  }
  return attempt.http_status !== undefined && attempt.http_status >= 400;
}

/** A failed job that was manually retried is pending again, with its
 * attempt history kept and max_attempts raised (ADR 0002). Show the
 * historical Failed row and a queued entry until the next attempt starts.
 */
export function isManualRetryQueued(job: TimelineJob): boolean {
  if (job.state !== "pending" || job.last_error) {
    return false;
  }
  // Manual retry raises max_attempts above the enqueue-time budget
  // (ADR 0002). Do not infer this from attempt history alone.
  if (job.max_attempts <= job.original_max_attempts) {
    return false;
  }
  if (job.attempt <= 0 || job.attempts.length !== job.attempt) {
    return false;
  }
  const last = job.attempts[job.attempts.length - 1];
  return last !== undefined && attemptFailed(last);
}

function appendManualRetryRows(
  rows: TimelineRow[],
  jobs: TimelineJob[],
): TimelineRow[] {
  const result = [...rows];
  for (const job of jobs) {
    if (!isManualRetryQueued(job)) {
      continue;
    }
    const lastAttempt = job.attempts[job.attempts.length - 1];
    if (!lastAttempt) {
      continue;
    }
    const alreadyQueued = result.some(
      (row) => row.type === "queued" && row.job.id === job.id,
    );
    if (alreadyQueued) {
      continue;
    }
    const failedAt = lastAttempt.finished_at;
    const exhausted = {
      ...job,
      state: "failed" as const,
      max_attempts: job.attempt,
      last_error: lastAttempt.error ?? job.last_error,
      updated_at: failedAt,
    };
    const insertAt = lastIndexForJob(result, job.id) + 1;
    result.splice(
      insertAt,
      0,
      {
        type: "final",
        at: failedAt,
        job: exhausted,
        currentState: job.state,
      },
      { type: "queued", at: job.updated_at, job },
    );
  }
  return result;
}

function lastIndexForJob(rows: TimelineRow[], jobId: number): number {
  for (let i = rows.length - 1; i >= 0; i -= 1) {
    const row = rows[i];
    if (!row) continue;
    if (row.type === "job" && row.job.id === jobId) return i;
    if (row.type === "attempt" && row.attempt.job_id === jobId) return i;
    if (row.type === "final" && row.job.id === jobId) return i;
    if (row.type === "queued" && row.job.id === jobId) return i;
  }
  return rows.length - 1;
}

export function queuedRetryDetail(job: TimelineJobInfo): string {
  return `Next attempt ${job.attempt + 1} of ${job.max_attempts} · same target`;
}

export function parseEventId(value: string | undefined): number | undefined {
  if (value === undefined || !/^[1-9]\d*$/.test(value)) {
    return undefined;
  }
  const id = Number(value);
  if (!Number.isSafeInteger(id)) {
    return undefined;
  }
  return id;
}
