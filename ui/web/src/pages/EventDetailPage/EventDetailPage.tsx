import { useLayoutEffect, useRef, useState } from "react";
import { useNavigate, useParams } from "react-router";
import {
  Banner,
  Button,
  ReceivedCount,
  Skeleton,
  StatusBadge,
} from "../../components";
import { isPollFailing } from "../../components/LiveIndicator";
import { Page } from "../../containers";
import { APIError } from "../../api/client";
import { useEventTimelineQuery, useRetryJobMutation } from "../../api/query";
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
  groupRowsByRun,
  parseEventId,
  queuedRetryDetail,
  rowsFromTimeline,
  type TimelineGroup,
  type TimelineRow,
} from "./timelineRows";
import { formatAttemptOutput } from "./attemptOutput";
import ReplayEventAction from "./ReplayEventAction";
import "./EventDetailPage.css";

function isMissingEventError(error: unknown): boolean {
  return (
    error instanceof APIError && (error.status === 404 || error.status === 400)
  );
}

function EventDetailPage() {
  const { eventId } = useParams();
  const navigate = useNavigate();
  const id = parseEventId(eventId);
  const query = useEventTimelineQuery(id);
  const notFound =
    id === undefined ||
    isMissingEventError(query.error) ||
    isMissingEventError(query.failureReason);
  const isLoading = id !== undefined && query.isPending && !query.data;
  const loadError = isPollFailing(query) && !query.data && !notFound;
  const staleError = isPollFailing(query) && Boolean(query.data);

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
            evt_?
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
  const groups = timeline
    ? groupRowsByRun(timeline, rowsFromTimeline(timeline))
    : [];
  const until = event ? replayableUntil(event.created_at) : undefined;

  return (
    <Page
      title={id}
      liveQueries={[query]}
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
            <ReplayEventAction
              eventId={event.id}
              createdAt={event.created_at}
            />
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

        {isLoading && !loadError ? (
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
                    timeZoneName: true,
                  })}{" "}
                  <ReceivedCount duplicateCount={event.duplicate_count} />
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
                <dd
                  className="event-detail__mono event-detail__truncate"
                  title={event.dedupe_key || undefined}
                >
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
                {groups.map((group) => (
                  <TimelineRunGroup
                    key={
                      group.run.kind === "original"
                        ? "original"
                        : `replay-${group.run.number}`
                    }
                    group={group}
                    onRefresh={() => query.refetch()}
                  />
                ))}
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
                  <dl className="event-detail__header-list">
                    {headerRows.map((row) => (
                      <div key={row.name} className="event-detail__header-row">
                        <dt className="event-detail__header-name">
                          {row.name}
                        </dt>
                        <dd className="event-detail__mono">{row.value}</dd>
                      </div>
                    ))}
                  </dl>
                </section>

                <section
                  className="event-detail__panel"
                  aria-labelledby="event-detail-body-heading"
                >
                  <div className="event-detail__panel-head">
                    <h2 id="event-detail-body-heading">Body</h2>
                    <div className="event-detail__body-toggle">
                      <button
                        type="button"
                        className="event-detail__body-toggle-option"
                        aria-pressed={canPretty && bodyMode === "pretty"}
                        disabled={!canPretty}
                        onClick={() => setBodyMode("pretty")}
                      >
                        Pretty
                      </button>
                      <span
                        className="event-detail__body-toggle-sep"
                        aria-hidden="true"
                      >
                        ·
                      </span>
                      <button
                        type="button"
                        className="event-detail__body-toggle-option"
                        aria-pressed={!canPretty || bodyMode === "raw"}
                        onClick={() => setBodyMode("raw")}
                      >
                        Raw
                      </button>
                    </div>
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

function TimelineRunGroup({
  group,
  onRefresh,
}: {
  group: TimelineGroup;
  onRefresh: () => Promise<unknown>;
}) {
  const items = (
    <ol className="event-detail__timeline">
      {group.rows.map((row, index) => (
        <TimelineItem
          key={`${row.type}-${row.at}-${index}`}
          row={row}
          onRefresh={onRefresh}
        />
      ))}
    </ol>
  );
  const { run } = group;
  if (run.kind === "original") {
    return (
      <>
        <p className="event-detail__run">
          Original run
          {run.at ? ` · ${formatAbsoluteTimestamp(run.at)}` : ""}
        </p>
        {items}
      </>
    );
  }
  const headingId = `event-detail-replay-${run.number}`;
  return (
    <section className="event-detail__replay" aria-labelledby={headingId}>
      <div className="event-detail__replay-head">
        <h3 id={headingId} className="event-detail__replay-title">
          <StatusBadge color="replay">Replay #{run.number}</StatusBadge>
        </h3>
        <p className="event-detail__replay-meta">
          <time dateTime={run.at}>{formatAbsoluteTimestamp(run.at)}</time>
          {` · ${run.jobCount} job${run.jobCount === 1 ? "" : "s"} created · evaluated with current rules · originals untouched`}
        </p>
      </div>
      {items}
    </section>
  );
}

function TimelineItem({
  row,
  onRefresh,
}: {
  row: TimelineRow;
  onRefresh: () => Promise<unknown>;
}) {
  const tone = rowTone(row);
  const showRetry =
    row.type === "final" &&
    row.job.state === "failed" &&
    row.currentState === "failed";
  return (
    <li className={`event-detail__item event-detail__item--${row.type}`}>
      <span
        className={`event-detail__dot event-detail__dot--${tone}`}
        aria-hidden="true"
      />
      <div className="event-detail__item-body">
        <p className="event-detail__item-title">{rowTitle(row)}</p>
        {rowDetail(row) ? (
          <p className="event-detail__item-detail" title={rowDetailTitle(row)}>
            {rowDetail(row)}
          </p>
        ) : null}
        {showRetry ? (
          <JobRetryAction jobId={row.job.id} onRefresh={onRefresh} />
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

const retryCopy = {
  button: "Retry",
  confirmPrompt: "Retry this job?",
  keep: "Keep",
  pending: "Retrying…",
  queuedTitle: "Queued · manual retry",
  conflict:
    "This job can’t be retried. It may already have been retried, or it is no longer failed.",
  conflictHint: "Refresh the timeline to see its current state.",
  refresh: "Refresh",
  missing: "Job not found. It may have been purged.",
  network: "Couldn’t reach the API. The job was not retried.",
} as const;

function retryStatus(error: unknown): number | undefined {
  return error instanceof APIError ? error.status : undefined;
}

function JobRetryAction({
  jobId,
  onRefresh,
}: {
  jobId: number;
  onRefresh: () => Promise<unknown>;
}) {
  const retry = useRetryJobMutation();
  const [confirming, setConfirming] = useState(false);
  const defaultRef = useRef<HTMLButtonElement>(null);
  const confirmRef = useRef<HTMLButtonElement>(null);
  const pendingRef = useRef<HTMLButtonElement>(null);
  const restoreDefaultFocus = useRef(false);
  const status = retryStatus(retry.error);

  useLayoutEffect(() => {
    if (retry.isPending) {
      pendingRef.current?.focus();
      return;
    }
    if (confirming) {
      confirmRef.current?.focus();
      return;
    }
    if (restoreDefaultFocus.current) {
      restoreDefaultFocus.current = false;
      defaultRef.current?.focus();
    }
  }, [confirming, retry.isPending]);

  function cancelConfirm() {
    restoreDefaultFocus.current = true;
    setConfirming(false);
  }

  async function refreshTimeline() {
    await onRefresh();
    retry.reset();
  }

  if (retry.isPending) {
    return (
      <div className="event-detail__item-actions" aria-busy="true">
        <Button
          ref={pendingRef}
          variant="secondary"
          size="small"
          className="retry-pending__button"
          disabled
          aria-busy="true"
        >
          <span className="retry-spinner" aria-hidden="true" />
          {retryCopy.pending}
        </Button>
        <span className="visually-hidden" aria-live="polite">
          {retryCopy.pending}
        </span>
      </div>
    );
  }

  if (status === 409) {
    return (
      <div
        className="event-detail__item-actions event-detail__item-actions--stack"
        role="alert"
      >
        <p className="retry-message retry-message--warning">
          {retryCopy.conflict}
          <span className="retry-message__hint">{retryCopy.conflictHint}</span>
        </p>
        <Button
          variant="ghost"
          size="small"
          onClick={() => void refreshTimeline()}
        >
          {retryCopy.refresh}
        </Button>
      </div>
    );
  }

  if (status === 404) {
    return (
      <p className="retry-message retry-message--error" role="alert">
        {retryCopy.missing}
      </p>
    );
  }

  if (retry.error) {
    return (
      <div className="event-detail__item-actions event-detail__item-actions--stack">
        <p className="retry-message retry-message--warning" role="alert">
          {retryCopy.network}
        </p>
        <Button
          ref={defaultRef}
          variant="secondary"
          size="small"
          onClick={() => {
            retry.reset();
            setConfirming(true);
          }}
        >
          {retryCopy.button}
        </Button>
      </div>
    );
  }

  if (confirming) {
    const promptId = `retry-prompt-${jobId}`;
    return (
      <div
        className="event-detail__item-actions"
        role="group"
        aria-labelledby={promptId}
        onKeyDown={(event) => {
          if (event.key === "Escape") {
            event.preventDefault();
            cancelConfirm();
          }
        }}
      >
        <p className="retry-confirm__prompt" id={promptId}>
          {retryCopy.confirmPrompt}
        </p>
        <Button
          ref={confirmRef}
          variant="primary"
          size="small"
          onClick={() => {
            retry.mutate(jobId);
          }}
        >
          {retryCopy.button}
        </Button>
        <Button variant="ghost" size="small" onClick={cancelConfirm}>
          {retryCopy.keep}
        </Button>
      </div>
    );
  }

  return (
    <div className="event-detail__item-actions">
      <Button
        ref={defaultRef}
        variant="secondary"
        size="small"
        onClick={() => {
          setConfirming(true);
        }}
      >
        {retryCopy.button}
      </Button>
    </div>
  );
}

function rowTone(row: TimelineRow): "success" | "danger" | "info" | "neutral" {
  if (row.type === "arrival" || row.type === "job") {
    return "neutral";
  }
  if (row.type === "matches") {
    return "success";
  }
  if (row.type === "queued") {
    return "info";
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
  if (row.type === "queued") {
    return retryCopy.queuedTitle;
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

function rowDetailTitle(row: TimelineRow): string | undefined {
  if (row.type !== "attempt" || row.attempt.output_omitted) {
    return undefined;
  }
  const text = bytesToUtf8(decodeBase64Bytes(row.attempt.output));
  if (!text) {
    return undefined;
  }
  return row.attempt.output_truncated ? `${text} (truncated)` : text;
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
  if (row.type === "queued") {
    return queuedRetryDetail(row.job);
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
      parts.push(formatAttemptOutput(text, Boolean(attempt.output_truncated)));
    } else if (attempt.output_truncated) {
      parts.push("output omitted (truncated)");
    }
  }
  return parts.join(" · ");
}

export default EventDetailPage;
