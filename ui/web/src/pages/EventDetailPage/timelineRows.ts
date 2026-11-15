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

/** Jobs created within this window of each other belong to one routing
 * pass: the ingest that stored the event (original run) or one replay. A
 * routing pass enqueues all of its jobs in a single transaction, so its
 * created_at values sit within milliseconds of each other.
 */
export const RUN_WINDOW_MS = 1000;

export type TimelineRun =
  | { kind: "original"; at: string }
  | { kind: "replay"; number: number; at: string; jobCount: number };

export type TimelineGroup = { run: TimelineRun; rows: TimelineRow[] };

/** Splits timeline rows into the original run and one group per replay
 * (Replay #1, #2, …). Replays are not stored as their own records; a job
 * created more than RUN_WINDOW_MS after the event arrived came from a
 * replay, and jobs created within RUN_WINDOW_MS of each other share one.
 *
 * Accepted MVP limitation: two replays started less than RUN_WINDOW_MS
 * apart show as one Replay #n card with their jobs combined. Likewise, a
 * library caller that sets NewEvent.CreatedAt more than RUN_WINDOW_MS in
 * the past gets its ingest jobs (stamped at enqueue time) labelled as a
 * replay; postkeepd never does that. A stored replay marker on jobs is the
 * follow-up fix (Next), not part of PK-36.
 */
export function groupRowsByRun(
  timeline: EventTimeline,
  rows: TimelineRow[],
): TimelineGroup[] {
  const arrival = Date.parse(timeline.event.created_at);
  const sorted = [...timeline.jobs].sort(
    (a, b) =>
      Date.parse(a.created_at) - Date.parse(b.created_at) || a.id - b.id,
  );
  const runOf = new Map<number, number>();
  const replays: { at: string; jobCount: number }[] = [];
  let runStart: number | undefined;
  for (const job of sorted) {
    const at = Date.parse(job.created_at);
    if (replays.length === 0 && at - arrival <= RUN_WINDOW_MS) {
      runOf.set(job.id, 0);
      continue;
    }
    const current = replays[replays.length - 1];
    if (
      current === undefined ||
      runStart === undefined ||
      at - runStart > RUN_WINDOW_MS
    ) {
      replays.push({ at: job.created_at, jobCount: 1 });
      runStart = at;
    } else {
      current.jobCount += 1;
    }
    runOf.set(job.id, replays.length);
  }

  const groups: TimelineGroup[] = [
    { run: { kind: "original", at: timeline.event.created_at }, rows: [] },
    ...replays.map((replay, index) => ({
      run: {
        kind: "replay" as const,
        number: index + 1,
        at: replay.at,
        jobCount: replay.jobCount,
      },
      rows: [],
    })),
  ];
  for (const row of rows) {
    const jobId = rowJobId(row);
    const index = jobId === undefined ? 0 : (runOf.get(jobId) ?? 0);
    groups[index]?.rows.push(row);
  }
  return groups;
}

function rowJobId(row: TimelineRow): number | undefined {
  switch (row.type) {
    case "arrival":
      return undefined;
    case "matches":
      return row.matches[0]?.job_id;
    case "attempt":
      return row.attempt.job_id;
    default:
      return row.job.id;
  }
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
