import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { act, renderHook } from "@testing-library/react";
import type { ReactNode } from "react";
import { describe, expect, it } from "vitest";
import { queryKeys, useRequeueDeadLettersMutation } from "./query";
import { jobFixture } from "../test/fixtures";
import { stubApi } from "../test/render";

describe("useRequeueDeadLettersMutation", () => {
  it("invalidates only dead-letters, jobs, counts and queues", async () => {
    stubApi({ requeue: { requeued: [jobFixture(7)], skipped: [] } });
    const client = new QueryClient({
      defaultOptions: {
        queries: { retry: false },
        mutations: { retry: false },
      },
    });
    const keys = {
      counts: queryKeys.counts,
      jobs: queryKeys.jobs({}),
      queues: queryKeys.queues({}),
      deadLetters: queryKeys.deadLetters({}),
      events: queryKeys.events({}),
      timeline: queryKeys.eventTimeline(1),
    };
    for (const key of Object.values(keys)) {
      client.setQueryData(key, { marker: key[0] });
    }

    function wrapper({ children }: { children: ReactNode }) {
      return (
        <QueryClientProvider client={client}>{children}</QueryClientProvider>
      );
    }

    const { result } = renderHook(() => useRequeueDeadLettersMutation(), {
      wrapper,
    });
    await act(async () => {
      await result.current.mutateAsync([7]);
    });

    expect(client.getQueryState(keys.deadLetters)?.isInvalidated).toBe(true);
    expect(client.getQueryState(keys.jobs)?.isInvalidated).toBe(true);
    expect(client.getQueryState(keys.counts)?.isInvalidated).toBe(true);
    expect(client.getQueryState(keys.queues)?.isInvalidated).toBe(true);
    expect(client.getQueryState(keys.events)?.isInvalidated).toBe(false);
    expect(client.getQueryState(keys.timeline)?.isInvalidated).toBe(false);
  });
});
