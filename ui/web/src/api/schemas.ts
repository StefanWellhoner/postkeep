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
  headers: z.record(z.string(), z.string()),
  dedupe_key: z.string().optional(),
  job_count: z.number().int().nonnegative(),
  outcome: eventOutcomeSchema,
});

export const eventsListSchema = z.object({
  events: z.array(eventItemSchema),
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
  scheduled_at: timestamp,
  last_error: z.string().optional(),
  created_at: timestamp,
  updated_at: timestamp,
});

export const jobsListSchema = z.object({
  jobs: z.array(jobItemSchema),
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

export type EventOutcome = z.infer<typeof eventOutcomeSchema>;
export type JobState = z.infer<typeof jobStateSchema>;
export type DisplayState = z.infer<typeof displayStateSchema>;
export type EventItem = z.infer<typeof eventItemSchema>;
export type EventsList = z.infer<typeof eventsListSchema>;
export type JobItem = z.infer<typeof jobItemSchema>;
export type JobsList = z.infer<typeof jobsListSchema>;
export type QueueListItem = z.infer<typeof queueListItemSchema>;
export type QueuesList = z.infer<typeof queuesListSchema>;
export type Queue = z.infer<typeof queueSchema>;
export type JobCounts = z.infer<typeof jobCountsSchema>;
export type Counts = z.infer<typeof countsSchema>;
