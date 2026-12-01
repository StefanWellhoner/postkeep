import { Link } from "react-router";
import {
  Banner,
  Button,
  Card,
  Flex,
  StatusBadge,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "../../components";
import { isPollFailing } from "../../components/LiveIndicator";
import { Page, StatsCard } from "../../containers";
import { APIError } from "../../api/client";
import { useCountsQuery, useEventsQuery, useJobsQuery } from "../../api/query";
import type { Counts, JobCounts } from "../../api/schemas";
import { classNames } from "../../lib/classNames";
import { eventPath } from "../../lib/eventFields";
import { formatCount, formatTimestamp } from "../../lib/format";
import {
  displayStateColors,
  displayStateLabels,
  jobFilterStates,
} from "../../lib/status";
import "../listPage.css";
import "./OverviewPage.css";

function OverviewPage() {
  const counts = useCountsQuery();
  const events = useEventsQuery({ limit: 5 });
  const failed = useJobsQuery({ displayState: "failed", limit: 5 });
  const data = counts.data;
  const queries = [counts, events, failed];
  const failing = queries.some(isPollFailing);
  const hasData = queries.some((query) => query.data !== undefined);
  // First-load copy only when no Overview query has data (PK-99 / Dana).
  // If any query has data, use the stale banner so it matches Stale · retrying.
  const loadError = failing && !hasData;
  const staleError = failing && hasData;
  const loadErrorDetail = loadErrorMessage(queries);

  return (
    <Page
      title="Overview"
      liveQueries={[counts, events, failed]}
      showOfflineChip
      breadcrumb={[{ label: "Postkeep", href: "/" }]}
    >
      <div className="overview-page">
        {staleError || loadError ? (
          <Banner
            tone="warning"
            title={
              staleError ? "Can't reach the API" : "Couldn't load overview data"
            }
            action={
              <Button
                variant="ghost"
                size="small"
                onClick={() => {
                  void counts.refetch();
                  void events.refetch();
                  void failed.refetch();
                }}
              >
                Refresh now
              </Button>
            }
          >
            {staleError
              ? "Retrying every few seconds; lists may be stale."
              : loadErrorDetail}
          </Banner>
        ) : null}
        <p className="overview-page__intro">
          Live counts across the retained event log. Events are kept for 7 days
          (fixed).
        </p>
        <Flex direction="column" gap="medium">
          <Flex
            direction="row"
            justify="stretch"
            width="100%"
            gap="medium"
            wrap
          >
            <StatsCard
              title="Events · 24h"
              value={data ? data.events_24h : "—"}
              description={
                data ? `${formatCount(data.events)} in last 7 days` : "Loading…"
              }
              to="/events"
            />
            <StatsCard
              title="Failed jobs"
              value={data ? data.jobs.failed : "—"}
              description="Waiting for manual retry"
              to="/jobs?display_state=failed"
              tone="danger"
            />
            <StatsCard
              title="Running jobs"
              value={data ? data.jobs.running : "—"}
              description={
                data
                  ? `${formatCount(data.jobs.available)} waiting · ${formatCount(data.jobs.scheduled)} scheduled`
                  : "Loading…"
              }
              to="/jobs?display_state=running"
            />
            <StatsCard
              title="Queues"
              value={data ? data.queues : "—"}
              description={queueSubline(data)}
              to="/queues"
            />
          </Flex>

          <Card
            title="Jobs by state"
            actions={
              <Link className="overview-page__link" to="/jobs">
                View all jobs →
              </Link>
            }
            size="small"
          >
            <div className="overview-page__states">
              {jobFilterStates.map((state) => (
                <Link
                  key={state}
                  className="overview-page__state"
                  to={`/jobs?display_state=${state}`}
                >
                  <StatusBadge color={displayStateColors[state]}>
                    {displayStateLabels[state]}
                  </StatusBadge>
                  <span
                    className={classNames(
                      "overview-page__state-count",
                      state === "failed" &&
                        "overview-page__state-count--danger",
                    )}
                  >
                    {data ? formatCount(jobCount(data.jobs, state)) : "—"}
                  </span>
                </Link>
              ))}
            </div>
          </Card>

          <Flex
            direction="row"
            justify="stretch"
            width="100%"
            gap="medium"
            wrap
          >
            <Card
              className="overview-page__panel"
              title="Latest events"
              actions={
                <Link className="overview-page__link" to="/events">
                  View all →
                </Link>
              }
              size="small"
            >
              <Table
                caption="Latest events"
                size="small"
                className="overview-page__table"
              >
                <TableHeader>
                  <TableRow>
                    <TableHead>Received</TableHead>
                    <TableHead>Input</TableHead>
                    <TableHead>Path</TableHead>
                    <TableHead align="end">Jobs</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {(events.data?.events ?? []).map((event) => (
                    <TableRow key={event.id}>
                      <TableCell className="list-page__mono">
                        {formatTimestamp(event.created_at)}
                      </TableCell>
                      <TableCell className="list-page__input">
                        {event.endpoint || "—"}
                      </TableCell>
                      <TableCell className="list-page__path">
                        <Link
                          className="list-page__id-link"
                          to={`/events/${event.id}`}
                          aria-label={`Event ${event.id}, ${eventPath(event)}`}
                        >
                          {eventPath(event)}
                        </Link>
                      </TableCell>
                      <TableCell align="end">
                        {formatCount(event.job_count)}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              {events.isPending && !events.data ? (
                <p className="list-page__muted">Loading latest events…</p>
              ) : null}
              {events.data && events.data.events.length === 0 ? (
                <p className="list-page__muted">No events yet.</p>
              ) : null}
            </Card>

            <Card
              className="overview-page__panel"
              title="Recent failed jobs"
              actions={
                <Link
                  className="overview-page__link"
                  to="/jobs?display_state=failed"
                >
                  View failed →
                </Link>
              }
              size="small"
            >
              <Table
                caption="Recent failed jobs"
                size="small"
                className="overview-page__table"
              >
                <TableHeader>
                  <TableRow>
                    <TableHead>Job</TableHead>
                    <TableHead>Kind</TableHead>
                    <TableHead>Last error</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {(failed.data?.jobs ?? []).map((job) => (
                    <TableRow key={job.id}>
                      <TableCell className="list-page__id">
                        job {job.id}
                      </TableCell>
                      <TableCell className="list-page__kind">
                        {job.kind}
                      </TableCell>
                      <TableCell>
                        <span className="list-page__error">
                          {job.last_error || "—"}
                        </span>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
              {failed.isPending && !failed.data ? (
                <p className="list-page__muted">Loading failed jobs…</p>
              ) : null}
              {failed.data && failed.data.jobs.length === 0 ? (
                <p className="list-page__muted">No failed jobs.</p>
              ) : null}
            </Card>
          </Flex>
        </Flex>
      </div>
    </Page>
  );
}

function jobCount(jobs: JobCounts, state: keyof JobCounts): number {
  return jobs[state];
}

function queueSubline(data: Counts | undefined): string {
  if (!data) return "Loading…";
  if (data.queues_paused === 0) return "None paused";
  return `${formatCount(data.queues_paused)} paused`;
}

function loadErrorMessage(
  queries: {
    error: Error | null;
    data?: unknown;
    isError: boolean;
    failureCount: number;
  }[],
): string {
  const failed = queries.find((query) => isPollFailing(query) && !query.data);
  if (failed?.error instanceof APIError) {
    return failed.error.message;
  }
  return "Please try again.";
}

export default OverviewPage;
