import { useState } from "react";
import { Link } from "react-router";
import {
  Banner,
  Button,
  Skeleton,
  StatusBadge,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "../../components";
import { Page } from "../../containers";
import { APIError } from "../../api/client";
import {
  countNewerEvents,
  useCountsQuery,
  useEventsQuery,
} from "../../api/query";
import type { EventsList } from "../../api/schemas";
import { eventMethod, eventPath } from "../../lib/eventFields";
import { formatCount, formatRange, formatTimestamp } from "../../lib/format";
import { PAGE_FETCH_LIMIT, PAGE_SIZE, paginate } from "../../lib/page";
import { eventOutcomeColors, eventOutcomeLabels } from "../../lib/status";
import { useCursorPages } from "../../lib/useCursorPages";
import "../listPage.css";
const SAMPLE_BODY = '{"hello":"postkeep"}';

function sampleCommand(): string {
  return `curl -X POST ${window.location.origin}/in/NAME -d '${SAMPLE_BODY}'`;
}

function EventsPage() {
  const pages = useCursorPages();
  const eventsQuery = useEventsQuery({
    limit: PAGE_FETCH_LIMIT,
    before: pages.cursor,
  });
  const counts = useCountsQuery();
  const isFirstPage = pages.isFirst;
  const [pin, setPin] = useState<{
    headId?: number;
    data?: EventsList;
  }>({});
  const [copied, setCopied] = useState(false);
  // Newest row revealed by the last pill click; gets the accent bar (PK-44).
  const [highlightId, setHighlightId] = useState<number | undefined>();

  const incoming = eventsQuery.data;
  if (!isFirstPage && pin.data !== undefined) {
    setPin({});
  } else if (
    isFirstPage &&
    incoming &&
    (pin.headId === undefined || incoming.events[0]?.id === pin.headId) &&
    pin.data !== incoming
  ) {
    setPin({ headId: incoming.events[0]?.id, data: incoming });
  }

  const displayed = isFirstPage
    ? (pin.data ?? eventsQuery.data)
    : eventsQuery.data;
  const { items, hasNext } = paginate(displayed?.events ?? []);
  const newCount = isFirstPage
    ? countNewerEvents(pin.headId, eventsQuery.data?.events ?? [])
    : 0;
  const total = counts.data?.events;
  const start = items.length === 0 ? 0 : pages.pageIndex * PAGE_SIZE + 1;
  const end = pages.pageIndex * PAGE_SIZE + items.length;
  const isLoading = eventsQuery.isPending && !displayed;
  const loadError = eventsQuery.isError && !displayed;
  const staleError = eventsQuery.isError && Boolean(displayed);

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
        headId: eventsQuery.data.events[0]?.id,
        data: eventsQuery.data,
      });
    }
    pages.reset();
  }

  return (
    <Page
      title="Events"
      breadcrumb={[
        { label: "Postkeep", href: "/" },
        { label: "Events", href: "/events" },
      ]}
    >
      <div className="list-page">
        {counts.data ? (
          <p className="list-page__meta">
            {formatCount(counts.data.events)} events retained · kept 7 days
          </p>
        ) : null}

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

        {isLoading ? (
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

        {!isLoading && items.length === 0 && !loadError ? (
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
                      isFirstPage && index === 0 && event.id === highlightId
                        ? "list-page__row--new"
                        : undefined
                    }
                  >
                    <TableCell className="list-page__mono">
                      {formatTimestamp(event.created_at, {
                        milliseconds: true,
                      })}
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
