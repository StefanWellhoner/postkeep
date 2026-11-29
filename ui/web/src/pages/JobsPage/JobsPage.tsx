import { useEffect } from "react";
import { Link, useSearchParams } from "react-router";
import {
  Banner,
  Button,
  Select,
  Skeleton,
  StatusBadge,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "../../components";
import { isPollFailing } from "../../components/LiveIndicator";
import { Page } from "../../containers";
import { APIError } from "../../api/client";
import {
  useCountsQuery,
  useJobsQuery,
  useQueueCatalogQuery,
} from "../../api/query";
import { displayStates, type DisplayState } from "../../api/schemas";
import {
  formatCount,
  formatClock,
  formatRange,
  formatTimestamp,
} from "../../lib/format";
import { PAGE_FETCH_LIMIT, PAGE_SIZE, paginate } from "../../lib/page";
import {
  displayStateColors,
  displayStateLabels,
  jobFilterStates,
} from "../../lib/status";
import { useCursorPages } from "../../lib/useCursorPages";
import "../listPage.css";

function parseDisplayState(value: string | null): DisplayState | undefined {
  if (value && (displayStates as readonly string[]).includes(value)) {
    return value as DisplayState;
  }
  return undefined;
}

function JobsPage() {
  const [params, setParams] = useSearchParams();
  const displayState = parseDisplayState(params.get("display_state"));
  const queue = params.get("queue") ?? "";
  const kind = params.get("kind") ?? "";
  const pages = useCursorPages();
  const counts = useCountsQuery();
  const queues = useQueueCatalogQuery();
  const jobsQuery = useJobsQuery({
    limit: PAGE_FETCH_LIMIT,
    before: pages.cursor,
    displayState,
    queue: queue || undefined,
    kind: kind || undefined,
  });

  const resetPages = pages.reset;
  useEffect(() => {
    resetPages();
  }, [displayState, queue, kind, resetPages]);

  const { items, hasNext } = paginate(jobsQuery.data?.jobs ?? []);
  const start = items.length === 0 ? 0 : pages.pageIndex * PAGE_SIZE + 1;
  const end = pages.pageIndex * PAGE_SIZE + items.length;
  const filteredTotal =
    queue || kind ? undefined : filterTotal(counts.data?.jobs, displayState);
  const isLoading = jobsQuery.isPending && !jobsQuery.data;
  const loadError = isPollFailing(jobsQuery) && !jobsQuery.data;
  const staleError = isPollFailing(jobsQuery) && Boolean(jobsQuery.data);
  const kindOptions = uniqueKinds(items, kind);

  function updateFilter(next: {
    displayState?: string;
    queue?: string;
    kind?: string;
  }) {
    const search = new URLSearchParams();
    const nextState =
      next.displayState !== undefined
        ? next.displayState
        : (displayState ?? "");
    const nextQueue = next.queue !== undefined ? next.queue : queue;
    const nextKind = next.kind !== undefined ? next.kind : kind;
    if (nextState) search.set("display_state", nextState);
    if (nextQueue) search.set("queue", nextQueue);
    if (nextKind) search.set("kind", nextKind);
    setParams(search, { replace: true });
  }

  return (
    <Page
      title="Jobs"
      liveQueries={[jobsQuery]}
      breadcrumb={[
        { label: "Postkeep", href: "/" },
        { label: "Jobs", href: "/jobs" },
      ]}
    >
      <div className="list-page">
        <div className="list-page__toolbar">
          <nav className="list-page__states" aria-label="Filter jobs by state">
            <StateLink
              label="All"
              count={counts.data?.jobs.total}
              to="/jobs"
              active={!displayState}
              search={{ queue, kind }}
            />
            {jobFilterStates.map((state) => (
              <StateLink
                key={state}
                label={displayStateLabels[state]}
                count={counts.data?.jobs[state]}
                to="/jobs"
                active={displayState === state}
                search={{ display_state: state, queue, kind }}
                danger={state === "failed"}
              />
            ))}
          </nav>
        </div>

        <div className="list-page__filters">
          <Select
            label="Queue"
            size="small"
            value={queue}
            onChange={(event) => updateFilter({ queue: event.target.value })}
            options={[
              { value: "", label: "All queues" },
              ...(queues.data?.queues.map((item) => ({
                value: item.name,
                label: item.name,
              })) ?? (queue ? [{ value: queue, label: queue }] : [])),
            ]}
          />
          <Select
            label="Kind"
            size="small"
            value={kind}
            onChange={(event) => updateFilter({ kind: event.target.value })}
            options={[{ value: "", label: "All kinds" }, ...kindOptions]}
          />
          <p className="list-page__hint">
            No bulk actions in MVP — retry or cancel one job at a time.
          </p>
        </div>

        {staleError || loadError ? (
          <Banner
            tone="warning"
            title={staleError ? "Can't reach the API" : "Couldn't load jobs"}
            action={
              <Button
                variant="ghost"
                size="small"
                onClick={() => void jobsQuery.refetch()}
              >
                Refresh now
              </Button>
            }
          >
            {staleError
              ? "Retrying every few seconds; lists may be stale."
              : jobsQuery.error instanceof APIError
                ? jobsQuery.error.message
                : "Please try again."}
          </Banner>
        ) : null}

        {isLoading && !loadError ? (
          <div className="list-page__loading" aria-busy="true">
            <Skeleton label="Loading jobs" width="100%" height={36} />
            {Array.from({ length: 8 }, (_, index) => (
              <div className="list-page__skeleton-row" key={index}>
                <Skeleton width="100%" height={12} />
                <Skeleton width="100%" height={12} />
                <Skeleton width="100%" height={12} />
                <Skeleton width="100%" height={12} />
                <Skeleton width="100%" height={12} />
                <Skeleton width="100%" height={12} />
                <Skeleton width="100%" height={12} />
              </div>
            ))}
          </div>
        ) : null}

        {!isLoading && items.length === 0 && !loadError ? (
          <div className="list-page__empty">
            <h2>{emptyTitle(displayState)}</h2>
            <p>
              {displayState
                ? "Jobs in this state will appear here as they are processed."
                : "Jobs created from inbound events will appear here."}
            </p>
          </div>
        ) : null}

        {!isLoading && items.length > 0 ? (
          <>
            <Table caption="Jobs" size="small" className="list-table">
              <TableHeader>
                <TableRow>
                  <TableHead>Job</TableHead>
                  <TableHead>Kind</TableHead>
                  <TableHead>Queue / target</TableHead>
                  <TableHead>State</TableHead>
                  <TableHead>Attempt</TableHead>
                  <TableHead>Created</TableHead>
                  <TableHead>Last error</TableHead>
                  <TableHead>Source event</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((job) => (
                  <TableRow key={job.id}>
                    <TableCell className="list-page__id">
                      job {job.id}
                    </TableCell>
                    <TableCell className="list-page__kind">
                      {job.kind}
                    </TableCell>
                    <TableCell>{job.queue}</TableCell>
                    <TableCell>
                      <StatusBadge
                        color={displayStateColors[job.display_state]}
                      >
                        {displayStateLabels[job.display_state]}
                      </StatusBadge>
                    </TableCell>
                    <TableCell className="list-page__mono">
                      {job.attempt}/{job.max_attempts}
                    </TableCell>
                    <TableCell className="list-page__mono">
                      {formatTimestamp(job.created_at)}
                    </TableCell>
                    <TableCell>
                      {job.last_error ? (
                        <span className="list-page__error">
                          {job.last_error}
                        </span>
                      ) : job.display_state === "scheduled" ||
                        job.display_state === "retrying" ? (
                        <span className="list-page__muted">
                          runs at {formatClock(job.scheduled_at)}
                        </span>
                      ) : (
                        "—"
                      )}
                    </TableCell>
                    <TableCell className="list-page__id">
                      {job.event_id ?? "—"}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
            <div className="list-page__pagination">
              <p className="list-page__meta" aria-live="polite">
                {formatRange(start, end, filteredTotal)}
              </p>
              <div className="list-page__pagination-actions">
                <Button
                  variant="secondary"
                  size="small"
                  disabled={pages.isFirst}
                  onClick={pages.previous}
                >
                  Previous
                </Button>
                <Button
                  variant="secondary"
                  size="small"
                  disabled={!hasNext}
                  onClick={() => {
                    const last = items[items.length - 1];
                    if (last) pages.next(String(last.id));
                  }}
                >
                  Next
                </Button>
              </div>
            </div>
          </>
        ) : null}
      </div>
    </Page>
  );
}

function StateLink({
  label,
  count,
  to,
  search,
  active,
  danger = false,
}: {
  label: string;
  count?: number;
  to: string;
  search: Record<string, string | undefined>;
  active: boolean;
  danger?: boolean;
}) {
  const params = new URLSearchParams();
  for (const [key, value] of Object.entries(search)) {
    if (value) params.set(key, value);
  }
  const href = params.size > 0 ? `${to}?${params.toString()}` : to;
  return (
    <Link
      className={
        danger
          ? "list-page__state list-page__state--failed"
          : "list-page__state"
      }
      to={href}
      aria-current={active ? "page" : undefined}
    >
      {label}
      {count !== undefined ? (
        <span className="list-page__state-count">{formatCount(count)}</span>
      ) : null}
    </Link>
  );
}

function filterTotal(
  jobs: ({ total: number } & Partial<Record<DisplayState, number>>) | undefined,
  displayState: DisplayState | undefined,
): number | undefined {
  if (!jobs) return undefined;
  if (!displayState) return jobs.total;
  return jobs[displayState];
}

function uniqueKinds(items: Array<{ kind: string }>, selected: string) {
  const kinds = new Set<string>();
  if (selected) kinds.add(selected);
  for (const item of items) {
    if (item.kind) kinds.add(item.kind);
  }
  return Array.from(kinds, (value) => ({ value, label: value })).sort((a, b) =>
    a.label.localeCompare(b.label),
  );
}

function emptyTitle(displayState: DisplayState | undefined): string {
  if (!displayState) return "No jobs yet";
  return `No ${displayStateLabels[displayState].toLowerCase()} jobs`;
}

export default JobsPage;
