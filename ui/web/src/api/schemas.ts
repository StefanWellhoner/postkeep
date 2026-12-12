import { z } from "zod";

const timestamp = z.iso.datetime({ offset: true });

export const eventOutcomes = [
  "no_rule_matched",
  "jobs_pending",
  "all_succeeded",
  "some_failed",
  "cancelled",
] as const;

export const jobStates = [
  "pending",
  "running",
  "completed",
  "failed",
  "cancelled",
] as const;

export const displayStates = [
  "scheduled",
  "available",
  "running",
  "retrying",
  "completed",
  "failed",
  "cancelled",
] as const;

export const eventOutcomeSchema = z.enum(eventOutcomes);
export const jobStateSchema = z.enum(jobStates);
export const displayStateSchema = z.enum(displayStates);

export const eventItemSchema = z.object({
  id: z.number().int().positive(),
  created_at: timestamp,
  source: z.string(),
  endpoint: z.string(),
  content_type: z.string().optional(),
  method: z.string(),
  path: z.string(),
  dedupe_key: z.string().optional(),
  duplicate_count: z.number().int().nonnegative().optional(),
  job_count: z.number().int().nonnegative(),
  outcome: eventOutcomeSchema,
});

export const eventsListSchema = z.object({
  events: z.array(eventItemSchema),
  total: z.number().int().nonnegative().optional(),
  inputs: z.array(z.string()).optional(),
});

export const jobItemSchema = z.object({
  id: z.number().int().positive(),
  queue: z.string(),
  kind: z.string(),
  state: jobStateSchema,
  display_state: displayStateSchema,
  event_id: z.number().int().positive().optional(),
  attempt: z.number().int().nonnegative(),
  max_attempts: z.number().int().nonnegative(),
  original_max_attempts: z.number().int().positive(),
  scheduled_at: timestamp,
  last_error: z.string().optional(),
  created_at: timestamp,
  updated_at: timestamp,
});

export const jobsListSchema = z.object({
  jobs: z.array(jobItemSchema),
});

export const failureReasons = [
  "exhausted",
  "permanent",
  "lease_expired",
] as const;
// A plain string so a later server can add a reason without failing the
// whole list parse (PK-102). The UI shows a neutral "Failed" pill for
// values outside failureReasons.
export const failureReasonSchema = z.string().min(1);

export const deadLetterItemSchema = jobItemSchema.extend({
  failure_reason: failureReasonSchema,
});

export const deadLettersListSchema = z.object({
  jobs: z.array(deadLetterItemSchema),
});

// The skip reason stays a plain string so a reason added by a newer server
// cannot turn a successful re-queue into a validation error.
/** POST /api/events/replay (PK-52): a dry run or a finished bulk replay. */
export const bulkReplayResultSchema = z.object({
  dry_run: z.boolean(),
  matched: z.number().int().nonnegative(),
  max: z.number().int().positive(),
  over_limit: z.boolean(),
  replayed: z.number().int().nonnegative(),
  jobs: z.number().int().nonnegative(),
  skipped: z.number().int().nonnegative(),
});

export const requeueSkipSchema = z.object({
  id: z.number().int().positive(),
  reason: z.string(),
});

export const requeueResultSchema = z.object({
  requeued: z.array(jobItemSchema),
  skipped: z.array(requeueSkipSchema),
});

export const queueListItemSchema = z.object({
  id: z.number().int().positive(),
  name: z.string(),
  paused: z.boolean(),
  depth: z.number().int().nonnegative(),
  running: z.number().int().nonnegative(),
  failed: z.number().int().nonnegative(),
  created_at: timestamp,
  updated_at: timestamp,
});

export const queuesListSchema = z.object({
  queues: z.array(queueListItemSchema),
});

export const queueSchema = z.object({
  id: z.number().int().positive(),
  name: z.string(),
  paused: z.boolean(),
  created_at: timestamp,
  updated_at: timestamp,
});

export const jobCountsSchema = z.object({
  scheduled: z.number().int().nonnegative(),
  available: z.number().int().nonnegative(),
  running: z.number().int().nonnegative(),
  retrying: z.number().int().nonnegative(),
  completed: z.number().int().nonnegative(),
  failed: z.number().int().nonnegative(),
  cancelled: z.number().int().nonnegative(),
  total: z.number().int().nonnegative(),
});

export const countsSchema = z.object({
  events: z.number().int().nonnegative(),
  events_24h: z.number().int().nonnegative(),
  jobs: jobCountsSchema,
  queues: z.number().int().nonnegative(),
  queues_paused: z.number().int().nonnegative(),
  webhook_endpoints: z.number().int().nonnegative(),
  routing_rules: z.number().int().nonnegative(),
  http_targets: z.number().int().nonnegative(),
});

const base64Schema = z.string().refine(
  (value) => {
    if (value === "") {
      return true;
    }
    try {
      atob(value);
      return true;
    } catch {
      return false;
    }
  },
  { message: "expected standard base64" },
);

export const timelineKinds = ["arrival", "match", "job", "attempt"] as const;
export const timelineKindSchema = z.enum(timelineKinds);

export const timelineEventSchema = z.object({
  id: z.number().int().positive(),
  created_at: timestamp,
  source: z.string(),
  endpoint: z.string(),
  content_type: z.string().optional(),
  headers: z.record(z.string(), z.string()),
  body: base64Schema,
  dedupe_key: z.string().optional(),
  duplicate_count: z.number().int().nonnegative().optional(),
});

export const timelineRuleSchema = z.object({
  name: z.string().optional(),
  source: z.string(),
  endpoint: z.string().optional(),
  headers: z.record(z.string(), z.string()).optional(),
  kind: z.string(),
  queue: z.string(),
  max_attempts: z.number().int().nonnegative().optional(),
});

export const timelineJobInfoSchema = z.object({
  id: z.number().int().positive(),
  queue: z.string(),
  kind: z.string(),
  state: jobStateSchema,
  event_id: z.number().int().positive().optional(),
  attempt: z.number().int().nonnegative(),
  max_attempts: z.number().int().nonnegative(),
  original_max_attempts: z.number().int().positive(),
  scheduled_at: timestamp,
  last_error: z.string().optional(),
  created_at: timestamp,
  updated_at: timestamp,
});

export const timelineAttemptSchema = z.object({
  id: z.number().int().positive(),
  job_id: z.number().int().positive(),
  number: z.number().int().positive(),
  started_at: timestamp,
  finished_at: timestamp,
  error: z.string().optional(),
  output: base64Schema,
  http_status: z.number().int().positive().optional(),
  output_truncated: z.boolean(),
  output_original_size: z.number().int().nonnegative().optional(),
  output_omitted: z.boolean(),
});

export const timelineJobSchema = timelineJobInfoSchema.extend({
  attempts: z.array(timelineAttemptSchema),
});

export const timelineMatchSchema = z.object({
  rule: timelineRuleSchema,
  job_id: z.number().int().nonnegative(),
});

export const timelineEntrySchema = z.object({
  kind: timelineKindSchema,
  at: timestamp,
  event: timelineEventSchema.optional(),
  match: timelineMatchSchema.optional(),
  job: timelineJobInfoSchema.optional(),
  attempt: timelineAttemptSchema.optional(),
});

export const eventTimelineSchema = z.object({
  event: timelineEventSchema,
  matches: z.array(timelineRuleSchema),
  jobs: z.array(timelineJobSchema),
  entries: z.array(timelineEntrySchema),
  truncated: z.boolean(),
});

export type EventOutcome = z.infer<typeof eventOutcomeSchema>;
export type JobState = z.infer<typeof jobStateSchema>;
export type DisplayState = z.infer<typeof displayStateSchema>;
export type EventItem = z.infer<typeof eventItemSchema>;
export type EventsList = z.infer<typeof eventsListSchema>;
export type JobItem = z.infer<typeof jobItemSchema>;
export type JobsList = z.infer<typeof jobsListSchema>;
export type FailureReason = z.infer<typeof failureReasonSchema>;
export type DeadLetterItem = z.infer<typeof deadLetterItemSchema>;
export type DeadLettersList = z.infer<typeof deadLettersListSchema>;
export type BulkReplayResult = z.infer<typeof bulkReplayResultSchema>;
export type RequeueSkip = z.infer<typeof requeueSkipSchema>;
export type RequeueResult = z.infer<typeof requeueResultSchema>;
export type QueueListItem = z.infer<typeof queueListItemSchema>;
export type QueuesList = z.infer<typeof queuesListSchema>;
export type Queue = z.infer<typeof queueSchema>;
export type JobCounts = z.infer<typeof jobCountsSchema>;
export type Counts = z.infer<typeof countsSchema>;

export type TimelineKind = z.infer<typeof timelineKindSchema>;
export type TimelineEvent = z.infer<typeof timelineEventSchema>;
export type TimelineRule = z.infer<typeof timelineRuleSchema>;
export type TimelineJobInfo = z.infer<typeof timelineJobInfoSchema>;
export type TimelineAttempt = z.infer<typeof timelineAttemptSchema>;
export type TimelineJob = z.infer<typeof timelineJobSchema>;
export type TimelineMatch = z.infer<typeof timelineMatchSchema>;
export type TimelineEntry = z.infer<typeof timelineEntrySchema>;
export type EventTimeline = z.infer<typeof eventTimelineSchema>;
