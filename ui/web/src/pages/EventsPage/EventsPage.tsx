import { useEffect, useState } from "react";
import { Link, useSearchParams } from "react-router";
import {
  Banner,
  Button,
  ReceivedCount,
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
import {
  APIError,
  receivedPresets,
  type ReceivedPreset,
} from "../../api/client";
import {
  countNewerEvents,
  useCountsQuery,
  useEventsQuery,
} from "../../api/query";
import type { EventItem, EventsList } from "../../api/schemas";
import { eventMethod, eventPath } from "../../lib/eventFields";
import { formatCount, formatRange, formatTimestamp } from "../../lib/format";
import { PAGE_FETCH_LIMIT, PAGE_SIZE, paginate } from "../../lib/page";
import { eventOutcomeColors, eventOutcomeLabels } from "../../lib/status";
import { useCursorPages } from "../../lib/useCursorPages";
import BulkReplayAction from "./BulkReplayAction";
import "../listPage.css";

const SAMPLE_BODY = '{"hello":"postkeep"}';

function sampleCommand(): string {
  return `curl -X POST ${window.location.origin}/in/NAME -d '${SAMPLE_BODY}'`;
}

function parseReceived(value: string | null): ReceivedPreset | "" {
  if (value && (receivedPresets as readonly string[]).includes(value)) {
    return value as ReceivedPreset;
  }
  return "";
}

function hasFailedFromParam(value: string | null): boolean {
  return value === "1" || value === "true";
}

function eventsMetaLine(count: number, hasFilters: boolean): string {
  const noun = count === 1 ? "event" : "events";
  const n = formatCount(count);
  if (hasFilters) {
    return `${n} matching ${noun} · kept 7 days`;
  }
  return `${n} ${noun} retained · kept 7 days`;
}

function uniqueInputs(
  catalog: string[] | undefined,
  selected: string,
  items: EventItem[],
): string[] {
  const names = new Set<string>(catalog ?? []);
  for (const item of items) {
    if (item.endpoint) {
      names.add(item.endpoint);
    }
  }
  if (selected) {
    names.add(selected);
  }
  return [...names].sort();
}

function EventsPage() {
  const [params, setParams] = useSearchParams();
  const input = params.get("input") ?? "";
  const received = parseReceived(params.get("received"));
  const hasFailedJobs = hasFailedFromParam(params.get("has_failed_jobs"));
  const hasFilters = Boolean(input || received || hasFailedJobs);

  const pages = useCursorPages();
  const eventsQuery = useEventsQuery({
    limit: PAGE_FETCH_LIMIT,
    before: pages.cursor,
    input: input || undefined,
    received: received || undefined,
    hasFailedJobs: hasFailedJobs || undefined,
  });
  const counts = useCountsQuery();
  const isFirstPage = pages.isFirst;
  const filterKey = `${input}\0${received}\0${hasFailedJobs}`;
  const [pin, setPin] = useState<{
    filterKey?: string;
    headId?: number;
    data?: EventsList;
  }>({});
  const [copied, setCopied] = useState(false);
  // Newest row revealed by the last pill click; gets the accent bar (PK-44).
  const [highlightId, setHighlightId] = useState<number | undefined>();
  const activePin = pin.filterKey === filterKey ? pin : {};
  const activeHighlight = pin.filterKey === filterKey ? highlightId : undefined;

  const resetPages = pages.reset;
  useEffect(() => {
    resetPages();
  }, [input, received, hasFailedJobs, resetPages]);

  const incoming = eventsQuery.data;
  if (!isFirstPage && activePin.data !== undefined) {
    setPin({});
  } else if (
    isFirstPage &&
    incoming &&
    (activePin.headId === undefined ||
      incoming.events[0]?.id === activePin.headId) &&
    activePin.data !== incoming
  ) {
    setPin({
      filterKey,
      headId: incoming.events[0]?.id,
      data: incoming,
    });
  }

  const displayed = isFirstPage
    ? (activePin.data ?? eventsQuery.data)
    : eventsQuery.data;
  const { items, hasNext } = paginate(displayed?.events ?? []);
  const newCount = isFirstPage
    ? countNewerEvents(activePin.headId, eventsQuery.data?.events ?? [])
    : 0;
  const total =
    displayed?.total ?? (!hasFilters ? counts.data?.events : undefined);
  const start = items.length === 0 ? 0 : pages.pageIndex * PAGE_SIZE + 1;
  const end = pages.pageIndex * PAGE_SIZE + items.length;
  const isLoading = eventsQuery.isPending && !displayed;
  const loadError = isPollFailing(eventsQuery) && !displayed;
  const staleError = isPollFailing(eventsQuery) && Boolean(displayed);
  const inputOptions = uniqueInputs(displayed?.inputs, input, items);

  function updateFilter(next: {
    input?: string;
    received?: string;
    hasFailedJobs?: boolean;
  }) {
    const search = new URLSearchParams();
    const nextInput = next.input !== undefined ? next.input : input;
    const nextReceived = next.received !== undefined ? next.received : received;
    const nextFailed =
      next.hasFailedJobs !== undefined ? next.hasFailedJobs : hasFailedJobs;
    if (nextInput) search.set("input", nextInput);
    if (nextReceived) search.set("received", nextReceived);
    if (nextFailed) search.set("has_failed_jobs", "1");
    setParams(search, { replace: true });
  }

  function clearFilters() {
    updateFilter({ input: "", received: "", hasFailedJobs: false });
  }

  async function copyCommand() {
    try {
      await navigator.clipboard.writeText(sampleCommand());
      setCopied(true);
      window.setTimeout(() => setCopied(false), 2000);
    } catch {
      setCopied(false);
    }
  }

  function showLatest() {
    if (eventsQuery.data) {
      setHighlightId(eventsQuery.data.events[0]?.id);
      setPin({
        filterKey,
        headId: eventsQuery.data.events[0]?.id,
        data: eventsQuery.data,
      });
    }
    pages.reset();
  }

  const metaCount = total ?? counts.data?.events;
  const metaReady = metaCount !== undefined && (counts.data || displayed);

  return (
    <Page
      title="Events"
      liveQueries={[eventsQuery]}
      breadcrumb={[
        { label: "Postkeep", href: "/" },
        { label: "Events", href: "/events" },
      ]}
    >
      <div className="list-page">
        <div className="list-page__filters">
          <Select
            label="Input"
            size="small"
            layout="inline"
            value={input}
            onChange={(event) => updateFilter({ input: event.target.value })}
            options={[
              { value: "", label: "All inputs" },
              ...inputOptions.map((name) => ({ value: name, label: name })),
            ]}
          />
          <Select
            label="Received"
            size="small"
            layout="inline"
            value={received}
            onChange={(event) => updateFilter({ received: event.target.value })}
            options={[
              { value: "", label: "All time" },
              { value: "1h", label: "Last hour" },
              { value: "24h", label: "Last 24 hours" },
              { value: "7d", label: "Last 7 days" },
            ]}
          />
          <button
            type="button"
            className={
              hasFailedJobs
                ? "list-page__chip list-page__chip--active"
                : "list-page__chip list-page__chip--add"
            }
            aria-pressed={hasFailedJobs}
            onClick={() => updateFilter({ hasFailedJobs: !hasFailedJobs })}
          >
            {hasFailedJobs ? null : (
              <span className="list-page__chip-add" aria-hidden="true">
                +
              </span>
            )}
            Has failed jobs
            {hasFailedJobs ? (
              <span className="list-page__chip-remove" aria-hidden="true">
                ×
              </span>
            ) : null}
          </button>
          <BulkReplayAction
            input={input}
            received={received}
            hasFailedJobs={hasFailedJobs}
          />
          {metaReady ? (
            <p className="list-page__filters-count">
              {eventsMetaLine(metaCount ?? 0, hasFilters)}
            </p>
          ) : null}
        </div>

        {staleError || loadError ? (
          <Banner
            tone="warning"
            title={staleError ? "Can't reach the API" : "Couldn't load events"}
            action={
              <Button
                variant="ghost"
                size="small"
                onClick={() => void eventsQuery.refetch()}
              >
                Refresh now
              </Button>
            }
          >
            {staleError
              ? "Retrying every few seconds; lists may be stale."
              : eventsQuery.error instanceof APIError
                ? eventsQuery.error.message
                : "Please try again."}
          </Banner>
        ) : null}

        {isLoading && !loadError ? (
          <div className="list-page__loading" aria-busy="true">
            <Skeleton label="Loading events" width="100%" height={36} />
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

        {!isLoading && items.length === 0 && !loadError && !hasFilters ? (
          <div className="list-page__empty">
            <h2>No events yet</h2>
            <p>
              Send a request to one of your webhook endpoints. It shows up here
              within a few seconds.
            </p>
            <pre className="list-page__command">{sampleCommand()}</pre>
            <Button variant="secondary" onClick={() => void copyCommand()}>
              {copied ? "Copied" : "Copy command"}
            </Button>
          </div>
        ) : null}

        {!isLoading && items.length === 0 && !loadError && hasFilters ? (
          <div className="list-page__empty">
            <h2>No events match these filters</h2>
            <p>Try a different input, time range, or clear the filters.</p>
            <Button variant="secondary" onClick={clearFilters}>
              Clear filters
            </Button>
          </div>
        ) : null}

        {!isLoading && items.length > 0 ? (
          <>
            {newCount > 0 ? (
              <div className="list-page__pill-row">
                <button
                  type="button"
                  className="list-page__pill"
                  onClick={showLatest}
                >
                  <span aria-hidden="true">↑</span>
                  <span aria-live="polite">
                    {newCount >= PAGE_SIZE
                      ? `${PAGE_SIZE}+ new events`
                      : `${newCount} new event${newCount === 1 ? "" : "s"}`}
                  </span>
                </button>
              </div>
            ) : null}
            <Table caption="Recent events" size="small" className="list-table">
              <TableHeader>
                <TableRow>
                  <TableHead>Received</TableHead>
                  <TableHead>Input</TableHead>
                  <TableHead>Method</TableHead>
                  <TableHead>Path</TableHead>
                  <TableHead align="end">Jobs</TableHead>
                  <TableHead>Outcome</TableHead>
                  <TableHead>Event ID</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((event, index) => (
                  <TableRow
                    key={event.id}
                    className={
                      isFirstPage && index === 0 && event.id === activeHighlight
                        ? "list-page__row--new"
                        : undefined
                    }
                  >
                    <TableCell className="list-page__mono">
                      {formatTimestamp(event.created_at, {
                        milliseconds: true,
                      })}{" "}
                      <ReceivedCount duplicateCount={event.duplicate_count} />
                    </TableCell>
                    <TableCell className="list-page__input">
                      {event.endpoint || "—"}
                    </TableCell>
                    <TableCell className="list-page__mono">
                      {eventMethod(event)}
                    </TableCell>
                    <TableCell className="list-page__path">
                      {eventPath(event)}
                    </TableCell>
                    <TableCell align="end">
                      {formatCount(event.job_count)}
                    </TableCell>
                    <TableCell>
                      <StatusBadge color={eventOutcomeColors[event.outcome]}>
                        {eventOutcomeLabels[event.outcome]}
                      </StatusBadge>
                    </TableCell>
                    <TableCell className="list-page__id">
                      <Link
                        className="list-page__id-link"
                        to={`/events/${event.id}`}
                      >
                        {event.id}
                      </Link>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
            <div className="list-page__pagination">
              <p className="list-page__meta" aria-live="polite">
                {formatRange(start, end, total)}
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
            <p className="list-page__hint">
              Outcome is derived from the event&apos;s jobs. No free-text search
              in MVP.
            </p>
          </>
        ) : null}
      </div>
    </Page>
  );
}

export default EventsPage;
