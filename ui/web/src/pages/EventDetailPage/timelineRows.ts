import type {
  EventTimeline,
  JobState,
  TimelineAttempt,
  TimelineEvent,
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
  | { type: "final"; at: string; job: TimelineJobInfo };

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
        rows.push({ type: "final", at: job.updated_at, job });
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
        rows.push({ type: "final", at: job.updated_at, job });
      }
      index += 1;
      continue;
    }

    index += 1;
  }

  return rows;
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
