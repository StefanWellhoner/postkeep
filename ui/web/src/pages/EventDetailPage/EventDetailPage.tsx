import { useState } from "react";
import { useNavigate, useParams } from "react-router";
import {
  Banner,
  Button,
  SegmentedControl,
  Skeleton,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "../../components";
import { Page } from "../../containers";
import { APIError } from "../../api/client";
import { useEventTimelineQuery } from "../../api/query";
import type {
  JobState,
  TimelineAttempt,
  TimelineEvent,
  TimelineJobInfo,
  TimelineRule,
} from "../../api/schemas";
import {
  buildCurlCommand,
  bytesToUtf8,
  decodeBase64Bytes,
  prettyPrintBody,
  shortContentType,
} from "../../lib/eventBody";
import { eventMethod, eventPath } from "../../lib/eventFields";
import {
  formatAbsoluteTimestamp,
  formatBytes,
  formatDuration,
  formatTimestamp,
  isZeroTime,
  replayableUntil,
} from "../../lib/format";
import { displayHeaders } from "../../lib/redactHeaders";
import {
  parseEventId,
  rowsFromTimeline,
  type TimelineRow,
} from "./timelineRows";
import "./EventDetailPage.css";

function EventDetailPage() {
  const { eventId } = useParams();
  const navigate = useNavigate();
  const id = parseEventId(eventId);
  const query = useEventTimelineQuery(id);
  const notFound =
    id === undefined ||
    (query.error instanceof APIError &&
      (query.error.status === 404 || query.error.status === 400));
  const isLoading = id !== undefined && query.isPending && !query.data;
  const loadError = query.isError && !query.data && !notFound;
  const staleError = query.isError && Boolean(query.data);

  const [bodyMode, setBodyMode] = useState<"pretty" | "raw">("pretty");
  const [copied, setCopied] = useState(false);

  async function copyCurl(event: TimelineEvent) {
    try {
      await navigator.clipboard.writeText(
        buildCurlCommand(window.location.origin, event),
      );
      setCopied(true);
      window.setTimeout(() => setCopied(false), 2000);
    } catch {
      setCopied(false);
    }
  }

  if (notFound) {
    return (
      <Page
        title="Event not found"
        breadcrumb={[
          { label: "Postkeep", href: "/" },
          { label: "Events", href: "/events" },
        ]}
        centerContent
      >
        <div className="event-detail-missing">
          <p className="event-detail-missing__mark" aria-hidden="true">
            ?
          </p>
          <p className="event-detail-missing__chip">Retention: 7 days</p>
          <h2 className="event-detail-missing__title">Event not found</h2>
          <p className="event-detail-missing__copy">
            No event with this ID is in the log. Events are kept for 7 days, so
            this one may have been purged, or the ID is mistyped.
          </p>
          <p className="event-detail-missing__id">
            Event ID <code>{eventId ?? "—"}</code>
          </p>
          <Button onClick={() => navigate("/events")}>Back to events</Button>
        </div>
      </Page>
    );
  }

  const timeline = query.data;
  const event = timeline?.event;
  const headerRows = event ? displayHeaders(event.headers) : [];
  const bodyBytes = event ? decodeBase64Bytes(event.body) : new Uint8Array();
  const bodyText = event ? bytesToUtf8(bodyBytes) : undefined;
  const pretty = bodyText !== undefined ? prettyPrintBody(bodyText) : undefined;
  const canPretty = pretty !== undefined;
  const shownBody =
    bodyMode === "pretty" && pretty !== undefined
      ? pretty
      : (bodyText ?? undefined);
  const rows = timeline ? rowsFromTimeline(timeline) : [];
  const until = event ? replayableUntil(event.created_at) : undefined;

  return (
    <Page
      title={id}
      breadcrumb={[
        { label: "Postkeep", href: "/" },
        { label: "Events", href: "/events" },
        { label: String(id), href: `/events/${id}` },
      ]}
      aside={
        event ? (
          <>
            <Button variant="secondary" onClick={() => void copyCurl(event)}>
              {copied ? "Copied" : "Copy as curl"}
            </Button>
            <Button
              disabled
              title="Replay is not available yet. It ships in PK-36."
            >
              Replay event
            </Button>
          </>
        ) : undefined
      }
    >
      <div className="event-detail">
        {staleError || loadError ? (
          <Banner
            tone="warning"
            title={staleError ? "Can't reach the API" : "Couldn't load event"}
            action={
              <Button
                variant="ghost"
                size="small"
                onClick={() => void query.refetch()}
              >
                Refresh now
              </Button>
            }
          >
            {staleError
              ? "Retrying every few seconds; this view may be stale."
              : query.error instanceof APIError
                ? query.error.message
                : "Please try again."}
          </Banner>
        ) : null}

        {isLoading ? (
          <div className="event-detail__loading" aria-busy="true">
            <Skeleton label="Loading event" width="100%" height={88} />
            <Skeleton width="100%" height={240} />
          </div>
        ) : null}

        {event ? (
          <>
            <dl className="event-detail__meta">
              <div>
                <dt>Input</dt>
                <dd className="event-detail__input">{event.endpoint || "—"}</dd>
              </div>
              <div>
                <dt>Received</dt>
                <dd className="event-detail__mono">
                  {formatAbsoluteTimestamp(event.created_at, {
                    milliseconds: true,
                  })}
                </dd>
              </div>
              <div>
                <dt>Request</dt>
                <dd className="event-detail__mono">
                  {eventMethod(event)} {eventPath(event)}
                </dd>
              </div>
              <div>
                <dt>Dedupe key</dt>
                <dd className="event-detail__mono">
                  {event.dedupe_key || "—"}
                </dd>
              </div>
              <div>
                <dt>Body</dt>
                <dd>
                  {formatBytes(bodyBytes.length)}
                  {" · "}
                  {shortContentType(event.content_type)}
                </dd>
              </div>
              <div>
                <dt>Replayable until</dt>
                <dd>
                  {until ? formatAbsoluteTimestamp(until) : "—"}
                  <span className="event-detail__hint"> (7-day retention)</span>
                </dd>
              </div>
            </dl>

            <div className="event-detail__layout">
              <section
                className="event-detail__panel"
                aria-labelledby="event-detail-timeline-heading"
              >
                <div className="event-detail__panel-head">
                  <h2 id="event-detail-timeline-heading">
                    Event-to-job timeline
                  </h2>
                </div>
                <p className="event-detail__run">
                  Original run
                  {event.created_at
                    ? ` · ${formatAbsoluteTimestamp(event.created_at)}`
                    : ""}
                </p>
                <ol className="event-detail__timeline">
                  {rows.map((row, index) => (
                    <TimelineItem
                      key={`${row.type}-${row.at}-${index}`}
                      row={row}
                    />
                  ))}
                </ol>
                {timeline?.truncated ? (
                  <p className="event-detail__hint">
                    Some jobs or attempts were omitted from this timeline.
                  </p>
                ) : null}
              </section>

              <div className="event-detail__side">
                <section
                  className="event-detail__panel"
                  aria-labelledby="event-detail-headers-heading"
                >
                  <div className="event-detail__panel-head">
                    <h2 id="event-detail-headers-heading">Headers</h2>
                    <p className="event-detail__hint">
                      {headerRows.length} header
                      {headerRows.length === 1 ? "" : "s"}
                    </p>
                  </div>
                  <Table
                    caption="Event headers"
                    size="small"
                    className="event-detail__headers"
                  >
                    <TableHeader>
                      <TableRow>
                        <TableHead>Name</TableHead>
                        <TableHead>Value</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {headerRows.map((row) => (
                        <TableRow key={row.name}>
                          <TableCell className="event-detail__header-name">
                            {row.name}
                          </TableCell>
                          <TableCell className="event-detail__mono">
                            {row.value}
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </section>

                <section
                  className="event-detail__panel"
                  aria-labelledby="event-detail-body-heading"
                >
                  <div className="event-detail__panel-head">
                    <h2 id="event-detail-body-heading">Body</h2>
                    <SegmentedControl
                      aria-label="Body format"
                      value={canPretty ? bodyMode : "raw"}
                      onValueChange={(value) =>
                        setBodyMode(value === "pretty" ? "pretty" : "raw")
                      }
                      options={[
                        {
                          value: "pretty",
                          label: "Pretty",
                          disabled: !canPretty,
                        },
                        { value: "raw", label: "Raw" },
                      ]}
                    />
                  </div>
                  {shownBody !== undefined ? (
                    <pre className="event-detail__body">{shownBody}</pre>
                  ) : (
                    <p className="event-detail__hint">
                      Binary body · {formatBytes(bodyBytes.length)}
                    </p>
                  )}
                </section>
              </div>
            </div>
          </>
        ) : null}
      </div>
    </Page>
  );
}

function TimelineItem({ row }: { row: TimelineRow }) {
  const tone = rowTone(row);
  return (
    <li className={`event-detail__item event-detail__item--${row.type}`}>
      <span
        className={`event-detail__dot event-detail__dot--${tone}`}
        aria-hidden="true"
      />
      <div className="event-detail__item-body">
        <p className="event-detail__item-title">{rowTitle(row)}</p>
        {rowDetail(row) ? (
          <p className="event-detail__item-detail">{rowDetail(row)}</p>
        ) : null}
        {row.type === "final" && row.job.state === "failed" ? (
          <div className="event-detail__item-actions">
            <Button
              variant="secondary"
              size="small"
              disabled
              title="Retry and cancel ship in PK-41."
            >
              Retry job
            </Button>
            <Button
              variant="ghost"
              size="small"
              disabled
              title="Retry and cancel ship in PK-41."
            >
              Cancel job
            </Button>
          </div>
        ) : null}
      </div>
      <time className="event-detail__time" dateTime={row.at}>
        {isZeroTime(row.at)
          ? "—"
          : formatTimestamp(row.at, { milliseconds: true })}
      </time>
    </li>
  );
}

function rowTone(row: TimelineRow): "success" | "danger" | "info" | "neutral" {
  if (row.type === "arrival" || row.type === "job") {
    return "neutral";
  }
  if (row.type === "matches") {
    return "success";
  }
  if (row.type === "final") {
    return jobTone(row.job.state);
  }
  return attemptTone(row.attempt);
}

function jobTone(state: JobState): "success" | "danger" | "info" | "neutral" {
  if (state === "completed") return "success";
  if (state === "failed") return "danger";
  if (state === "running") return "info";
  return "neutral";
}

function attemptTone(
  attempt: TimelineAttempt,
): "success" | "danger" | "info" | "neutral" {
  if (isZeroTime(attempt.finished_at)) {
    return "info";
  }
  if (
    Boolean(attempt.error) ||
    (attempt.http_status !== undefined && attempt.http_status >= 400)
  ) {
    return "danger";
  }
  return "success";
}

function rowTitle(row: TimelineRow): string {
  if (row.type === "arrival") {
    return "Event arrived";
  }
  if (row.type === "matches") {
    const count = row.matches.length;
    return `${count} routing rule${count === 1 ? "" : "s"} matched`;
  }
  if (row.type === "job") {
    return `Job created · job ${row.job.id}`;
  }
  if (row.type === "attempt") {
    const tone = attemptTone(row.attempt);
    const duration = formatDuration(
      row.attempt.started_at,
      row.attempt.finished_at,
    );
    if (tone === "info") {
      return `Attempt ${row.attempt.number} running…`;
    }
    const status = tone === "success" ? "succeeded" : "failed";
    return duration
      ? `Attempt ${row.attempt.number} ${status} · ${duration}`
      : `Attempt ${row.attempt.number} ${status}`;
  }
  return finalTitle(row.job);
}

function finalTitle(job: TimelineJobInfo): string {
  const of = `${job.attempt} of ${job.max_attempts} attempts`;
  if (job.state === "completed") {
    return `Succeeded · ${of}`;
  }
  if (job.state === "failed") {
    return `Failed · ${of}`;
  }
  if (job.state === "cancelled") {
    return `Cancelled · ${of}`;
  }
  return `Job ${job.id} · ${of}`;
}

function rowDetail(row: TimelineRow): string {
  if (row.type === "arrival") {
    const bytes = decodeBase64Bytes(row.event.body).length;
    return `${eventMethod(row.event)} ${eventPath(row.event)} · ${formatBytes(bytes)}`;
  }
  if (row.type === "matches") {
    return row.matches.map((match) => ruleSummary(match.rule)).join(" · ");
  }
  if (row.type === "job") {
    const parts = [row.job.kind];
    if (row.job.queue) {
      parts.push(`queue ${row.job.queue}`);
    }
    return parts.join(" · ");
  }
  if (row.type === "attempt") {
    return attemptDetail(row.attempt);
  }
  return row.job.last_error ?? "";
}

function ruleSummary(rule: TimelineRule): string {
  const name = rule.name || rule.kind;
  if (rule.kind.startsWith("forward.")) {
    return `${name} → ${rule.kind}${rule.queue ? ` · queue ${rule.queue}` : ""}`;
  }
  return `${name} → queue ${rule.queue || "default"}`;
}

function attemptDetail(attempt: TimelineAttempt): string {
  const parts: string[] = [];
  if (attempt.http_status !== undefined) {
    parts.push(`HTTP ${attempt.http_status}`);
  }
  if (attempt.error) {
    parts.push(attempt.error);
  }
  if (attempt.output_omitted) {
    parts.push("output omitted");
  } else {
    const text = bytesToUtf8(decodeBase64Bytes(attempt.output));
    if (text && text.length > 0) {
      const clipped = text.length > 160 ? `${text.slice(0, 160)}…` : text;
      parts.push(`output: ${clipped}`);
    }
  }
  if (attempt.output_truncated) {
    parts.push("(truncated)");
  }
  return parts.join(" · ");
}

export default EventDetailPage;
