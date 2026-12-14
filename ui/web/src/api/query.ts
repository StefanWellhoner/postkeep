import {
  QueryClient,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import {
  defaultListLimit,
  fetchCounts,
  fetchDeadLetters,
  fetchEventTimeline,
  fetchEvents,
  fetchJobs,
  fetchQueues,
  pauseQueue,
  replayEvent,
  bulkReplay,
  type BulkReplayFilter,
  requeueDeadLetters,
  resumeQueue,
  retryJob,
  type DeadLettersQuery,
  type EventsQuery,
  type JobsQuery,
  APIError,
  type QueuesQuery,
} from "./client";
import type { EventItem } from "./schemas";

export const POLL_INTERVAL_MS = 5000;
export const QUEUE_CATALOG_STALE_TIME_MS = 30 * 60 * 1000;

/** Retry once, like the default, but not for 4xx client errors (PK-91). */
export function retryUnlessClientError(
  failureCount: number,
  error: Error,
): boolean {
  if (error instanceof APIError && error.status >= 400 && error.status < 500) {
    return false;
  }
  return failureCount < 1;
}

export function pollInterval(): number | false {
  return import.meta.env.MODE === "test" ? false : POLL_INTERVAL_MS;
}

export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: {
        retry: 1,
        refetchOnWindowFocus: true,
      },
    },
  });
}

export const queryKeys = {
  counts: ["counts"] as const,
  events: (query: EventsQuery) => ["events", query] as const,
  jobs: (query: JobsQuery) => ["jobs", query] as const,
  queues: (query: QueuesQuery) => ["queues", query] as const,
  deadLetters: (query: DeadLettersQuery) => ["dead-letters", query] as const,
  eventTimeline: (id: number) => ["event-timeline", id] as const,
};

// Polling pauses while the tab is hidden and refetches on focus (PK-44).
const listQueryOptions = {
  refetchInterval: pollInterval(),
  refetchIntervalInBackground: false,
};

export function useCountsQuery() {
  return useQuery({
    queryKey: queryKeys.counts,
    queryFn: fetchCounts,
    ...listQueryOptions,
  });
}

export function useEventsQuery(query: EventsQuery = {}) {
  const request = { limit: defaultListLimit, ...query };
  return useQuery({
    queryKey: queryKeys.events(request),
    queryFn: () => fetchEvents(request),
    ...listQueryOptions,
  });
}

export function useEventTimelineQuery(id: number | undefined) {
  return useQuery({
    queryKey: queryKeys.eventTimeline(id ?? 0),
    queryFn: () => {
      if (id === undefined) {
        throw new Error("event id is required");
      }
      return fetchEventTimeline(id);
    },
    enabled: id !== undefined,
    retry: retryUnlessClientError,
    ...listQueryOptions,
  });
}

export function useJobsQuery(query: JobsQuery = {}) {
  const request = { limit: defaultListLimit, ...query };
  return useQuery({
    queryKey: queryKeys.jobs(request),
    queryFn: () => fetchJobs(request),
    ...listQueryOptions,
  });
}

export function useDeadLettersQuery(query: DeadLettersQuery = {}) {
  const request = { limit: defaultListLimit, ...query };
  return useQuery({
    queryKey: queryKeys.deadLetters(request),
    queryFn: () => fetchDeadLetters(request),
    ...listQueryOptions,
  });
}

export function useQueuesQuery(query: QueuesQuery = {}) {
  const request = { limit: defaultListLimit, ...query };
  return useQuery({
    queryKey: queryKeys.queues(request),
    queryFn: () => fetchQueues(request),
    ...listQueryOptions,
  });
}

export function useQueueCatalogQuery() {
  const request = { limit: 1000 };
  return useQuery({
    queryKey: queryKeys.queues(request),
    queryFn: () => fetchQueues(request),
    staleTime: QUEUE_CATALOG_STALE_TIME_MS,
    refetchInterval: false,
  });
}

export function usePauseQueueMutation() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: pauseQueue,
    onSuccess: async () => {
      await queryClient.invalidateQueries();
    },
  });
}

export function useResumeQueueMutation() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: resumeQueue,
    onSuccess: async () => {
      await queryClient.invalidateQueries();
    },
  });
}

export function useRetryJobMutation() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: retryJob,
    onSuccess: async () => {
      await queryClient.invalidateQueries();
    },
  });
}

// Re-queue only changes dead-letter, job, count and queue views. Invalidating
// just those prefixes avoids refetching events and timelines (PK-102).
const requeueInvalidatePrefixes = [
  ["dead-letters"],
  ["jobs"],
  queryKeys.counts,
  ["queues"],
] as const;

export function useRequeueDeadLettersMutation() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: requeueDeadLetters,
    onSuccess: async () => {
      await Promise.all(
        requeueInvalidatePrefixes.map((queryKey) =>
          queryClient.invalidateQueries({ queryKey }),
        ),
      );
    },
  });
}

/** Counts what a bulk replay would do; changes nothing, so no invalidation. */
export function useBulkReplayDryRunMutation() {
  return useMutation({
    mutationFn: (filter: BulkReplayFilter) => bulkReplay(filter, true),
  });
}

export function useBulkReplayMutation() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (filter: BulkReplayFilter) => bulkReplay(filter, false),
    onSuccess: async () => {
      await queryClient.invalidateQueries();
    },
  });
}

export function useReplayEventMutation() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: replayEvent,
    onSuccess: async () => {
      await queryClient.invalidateQueries();
    },
  });
}

export function countNewerEvents(
  pinnedHeadId: number | undefined,
  incoming: EventItem[],
): number {
  if (pinnedHeadId === undefined || incoming.length === 0) {
    return 0;
  }
  const index = incoming.findIndex((event) => event.id === pinnedHeadId);
  if (index >= 0) {
    return index;
  }
  if (incoming.every((event) => event.id > pinnedHeadId)) {
    return incoming.length;
  }
  return 0;
}
