import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, type RenderOptions } from "@testing-library/react";
import type { ReactElement, ReactNode } from "react";
import { MemoryRouter } from "react-router";
import { vi } from "vitest";
import { ToastProvider } from "../components";
import {
  countsFixture,
  eventFixture,
  jobFixture,
  queueFixture,
  timelineFixture,
} from "./fixtures";

export function createTestQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false, refetchOnWindowFocus: false },
      mutations: { retry: false },
    },
  });
}

export function jsonResponse(data: unknown, status = 200): Promise<Response> {
  return Promise.resolve(
    new Response(JSON.stringify(data), {
      status,
      statusText: status === 200 ? "OK" : "Error",
      headers: { "Content-Type": "application/json" },
    }),
  );
}

export type ApiStub = {
  counts?: unknown;
  events?: unknown;
  jobs?: unknown;
  queues?: unknown;
  pause?: unknown;
  resume?: unknown;
  timeline?: unknown | (() => unknown);
  timelineStatus?: number;
  retry?: unknown;
  retryStatus?: number;
  retryWait?: Promise<void>;
  retryNetworkError?: boolean;
  onRetry?: () => void;
  deadLetters?: unknown;
  deadLettersStatus?: number;
  requeue?: unknown;
  requeueStatus?: number;
  requeueWait?: Promise<void>;
  requeueNetworkError?: boolean;
  onRequeue?: (body: unknown) => void;
  replay?: unknown;
  replayStatus?: number;
  replayWait?: Promise<void>;
  replayNetworkError?: boolean;
  onReplay?: () => void;
  /** POST /api/events/replay: gets the parsed body, returns the response. */
  bulkReplay?: (body: Record<string, unknown>) => {
    data: unknown;
    status?: number;
  };
  /** POST /api/events/replay fails at the network level for real runs. */
  bulkReplayNetworkError?: boolean;
};

export function defaultApiData() {
  return {
    counts: countsFixture,
    events: {
      events: [
        eventFixture(21),
        eventFixture(20, {
          endpoint: "stripe",
          outcome: "all_succeeded",
          job_count: 1,
          method: "POST",
          path: "/in/stripe",
        }),
      ],
    },
    jobs: {
      jobs: [
        jobFixture(5),
        jobFixture(4, {
          state: "failed",
          display_state: "failed",
          last_error: "HTTP 502 from orders-svc",
          attempt: 3,
        }),
      ],
    },
    queues: {
      queues: [
        queueFixture(1, "default"),
        queueFixture(2, "mail", {
          paused: true,
          depth: 38,
          running: 0,
          failed: 6,
        }),
        queueFixture(3, "webhooks-out", { depth: 0, running: 3 }),
      ],
    },
  };
}

export function stubApi(data: ApiStub = {}): ReturnType<typeof vi.fn> {
  const resolved = { ...defaultApiData(), ...data };
  const fetchMock = vi.fn((input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input);
    const method = (init?.method ?? "GET").toUpperCase();
    if (url.startsWith("/api/counts")) return jsonResponse(resolved.counts);
    if (url.includes("/timeline")) {
      if (data.timeline !== undefined) {
        const payload =
          typeof data.timeline === "function" ? data.timeline() : data.timeline;
        return jsonResponse(payload, data.timelineStatus ?? 200);
      }
      return jsonResponse(timelineFixture(), 200);
    }
    if (method === "POST" && /\/api\/events\/\d+\/replay(?:\?|$)/.test(url)) {
      data.onReplay?.();
      const respond = () => {
        if (data.replayNetworkError) {
          return Promise.reject(new TypeError("Failed to fetch"));
        }
        return jsonResponse(
          data.replay ?? { jobs: [] },
          data.replayStatus ?? 200,
        );
      };
      return data.replayWait ? data.replayWait.then(respond) : respond();
    }
    if (method === "POST" && /^\/api\/events\/replay(?:\?|$)/.test(url)) {
      const body: unknown =
        typeof init?.body === "string" ? JSON.parse(init.body) : {};
      if (
        data.bulkReplayNetworkError &&
        !(body as Record<string, unknown>).dry_run
      ) {
        return Promise.reject(new TypeError("Failed to fetch"));
      }
      const res = data.bulkReplay?.(body as Record<string, unknown>) ?? {
        data: { error: "not stubbed" },
        status: 500,
      };
      return jsonResponse(res.data, res.status ?? 200);
    }
    if (url.startsWith("/api/dead-letters/requeue")) {
      data.onRequeue?.(
        typeof init?.body === "string" ? JSON.parse(init.body) : undefined,
      );
      const respond = () => {
        if (data.requeueNetworkError) {
          return Promise.reject(new TypeError("Failed to fetch"));
        }
        return jsonResponse(
          data.requeue ?? { requeued: [], skipped: [] },
          data.requeueStatus ?? 200,
        );
      };
      return data.requeueWait ? data.requeueWait.then(respond) : respond();
    }
    if (url.startsWith("/api/dead-letters")) {
      return jsonResponse(
        data.deadLetters ?? { jobs: [] },
        data.deadLettersStatus ?? 200,
      );
    }
    if (url.startsWith("/api/events")) return jsonResponse(resolved.events);
    if (method === "POST" && /\/api\/jobs\/\d+\/retry(?:\?|$)/.test(url)) {
      data.onRetry?.();
      if (data.retryWait) {
        return data.retryWait.then(() => {
          if (data.retryNetworkError) {
            return Promise.reject(new TypeError("Failed to fetch"));
          }
          return jsonResponse(
            data.retry ?? { error: "job cannot be retried" },
            data.retryStatus ?? 409,
          );
        });
      }
      if (data.retryNetworkError) {
        return Promise.reject(new TypeError("Failed to fetch"));
      }
      if (data.retry !== undefined) {
        return jsonResponse(data.retry, data.retryStatus ?? 200);
      }
      return jsonResponse(
        { error: "job cannot be retried" },
        data.retryStatus ?? 409,
      );
    }
    if (url.startsWith("/api/jobs")) return jsonResponse(resolved.jobs);
    if (method === "POST" && url.includes("/pause")) {
      return jsonResponse(
        resolved.pause ?? {
          id: 1,
          name: "default",
          paused: true,
          created_at: "2026-11-11T12:02:11.204Z",
          updated_at: "2026-11-11T12:03:00Z",
        },
      );
    }
    if (method === "POST" && url.includes("/resume")) {
      return jsonResponse(
        resolved.resume ?? {
          id: 2,
          name: "mail",
          paused: false,
          created_at: "2026-11-11T12:02:11.204Z",
          updated_at: "2026-11-11T12:03:00Z",
        },
      );
    }
    if (url.startsWith("/api/queues")) return jsonResponse(resolved.queues);
    return jsonResponse({ error: "not found" }, 404);
  });
  vi.stubGlobal("fetch", fetchMock);
  return fetchMock;
}

type ProvidersOptions = Omit<RenderOptions, "wrapper"> & {
  route?: string;
  queryClient?: QueryClient;
};

export function renderWithProviders(
  ui: ReactElement,
  options: ProvidersOptions = {},
) {
  const {
    route = "/",
    queryClient = createTestQueryClient(),
    ...renderOptions
  } = options;

  function Wrapper({ children }: { children: ReactNode }) {
    return (
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={[route]}>
          <ToastProvider>{children}</ToastProvider>
        </MemoryRouter>
      </QueryClientProvider>
    );
  }

  return {
    queryClient,
    ...render(ui, { wrapper: Wrapper, ...renderOptions }),
  };
}

export function liveChip(): HTMLElement {
  const el = document.querySelector<HTMLElement>(".live-indicator");
  if (!el) {
    throw new Error("no live indicator");
  }
  return el;
}
