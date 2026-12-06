import { useEffect, useMemo, useRef, useState } from "react";
import { Link, useSearchParams } from "react-router";
import {
  Banner,
  Button,
  Checkbox,
  Dialog,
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
  useDeadLettersQuery,
  useQueueCatalogQuery,
  useRequeueDeadLettersMutation,
} from "../../api/query";
import type { DeadLetterItem, RequeueSkip } from "../../api/schemas";
import { useToast } from "../../hooks/useToast";
import {
  formatAbsoluteTimestamp,
  formatRange,
  formatRelative,
} from "../../lib/format";
import { PAGE_FETCH_LIMIT, PAGE_SIZE, paginate } from "../../lib/page";
import { useCursorPages } from "../../lib/useCursorPages";
import {
  confirmTitle,
  deadLetterCopy,
  failureReasonColor,
  failureReasonLabel,
  nextRunsNote,
  partialTitle,
  requeueLabel,
  requeuedMessage,
  requeuedTitle,
  skipReasonLabel,
} from "./deadLetterCopy";
import "../listPage.css";
import "./DeadLettersPage.css";

type PartialResult = { requeued: number; skipped: RequeueSkip[] };

function DeadLettersPage() {
  const [params, setParams] = useSearchParams();
  const queue = params.get("queue") ?? "";
  const kind = params.get("kind") ?? "";
  const pages = useCursorPages();
  const counts = useCountsQuery();
  const queues = useQueueCatalogQuery();
  const query = useDeadLettersQuery({
    limit: PAGE_FETCH_LIMIT,
    before: pages.cursor,
    queue: queue || undefined,
    kind: kind || undefined,
  });
  const requeue = useRequeueDeadLettersMutation();
  const { pushToast } = useToast();

  const [selectedIds, setSelectedIds] = useState<ReadonlySet<number>>(
    () => new Set(),
  );
  const [target, setTarget] = useState<DeadLetterItem[] | null>(null);
  const [partial, setPartial] = useState<PartialResult | null>(null);
  // Set synchronously on confirm so a double click cannot POST twice before
  // React renders the disabled pending state.
  const inFlight = useRef(false);

  const resetPages = pages.reset;
  useEffect(() => {
    resetPages();
  }, [queue, kind, resetPages]);

  const { items, hasNext } = paginate(query.data?.jobs ?? []);
  const start = items.length === 0 ? 0 : pages.pageIndex * PAGE_SIZE + 1;
  const end = pages.pageIndex * PAGE_SIZE + items.length;
  const total = queue || kind ? undefined : counts.data?.jobs.failed;
  const isLoading = query.isPending && !query.data;
  const loadError = isPollFailing(query) && !query.data;
  const staleError = isPollFailing(query) && Boolean(query.data);
  const pending = requeue.isPending;

  // Drop ids that left this page so a later reappearance (re-failed after
  // a re-queue elsewhere) does not come back already checked (PK-102).
  // Adjust during render rather than in an effect, so the prune is applied
  // before paint and does not trip set-state-in-effect.
  const visibleIds = useMemo(
    () => new Set(items.map((job) => job.id)),
    [items],
  );
  const prunedSelectedIds = useMemo(() => {
    let changed = false;
    const next = new Set<number>();
    for (const id of selectedIds) {
      if (visibleIds.has(id)) next.add(id);
      else changed = true;
    }
    return changed ? next : selectedIds;
  }, [selectedIds, visibleIds]);
  if (prunedSelectedIds !== selectedIds) {
    setSelectedIds(prunedSelectedIds);
  }

  // Selection only counts rows still on this page: a job that left the list
  // (re-queued elsewhere, purged) drops out of it.
  const selected = useMemo(
    () => items.filter((job) => prunedSelectedIds.has(job.id)),
    [items, prunedSelectedIds],
  );
  const allSelected = items.length > 0 && selected.length === items.length;
  const someSelected = selected.length > 0 && !allSelected;

  function updateFilter(next: { queue?: string; kind?: string }) {
    clearSelection();
    const search = new URLSearchParams();
    const nextQueue = next.queue !== undefined ? next.queue : queue;
    const nextKind = next.kind !== undefined ? next.kind : kind;
    if (nextQueue) search.set("queue", nextQueue);
    if (nextKind) search.set("kind", nextKind);
    setParams(search, { replace: true });
  }

  function clearSelection() {
    setSelectedIds(new Set());
  }

  function toggle(id: number, checked: boolean) {
    setSelectedIds((current) => {
      const next = new Set(current);
      if (checked) next.add(id);
      else next.delete(id);
      return next;
    });
  }

  function toggleAll(checked: boolean) {
    setSelectedIds(checked ? new Set(items.map((job) => job.id)) : new Set());
  }

  function goNext() {
    const last = items[items.length - 1];
    if (!last) return;
    clearSelection();
    pages.next(String(last.id));
  }

  function goPrevious() {
    clearSelection();
    pages.previous();
  }

  function close() {
    if (pending) return;
    setTarget(null);
  }

  async function confirm() {
    if (!target || inFlight.current) return;
    inFlight.current = true;
    const jobs = target;
    setPartial(null);
    try {
      const result = await requeue.mutateAsync(jobs.map((job) => job.id));
      const done = new Set(result.requeued.map((job) => job.id));
      // Re-queued rows leave the selection; skipped rows stay selected.
      setSelectedIds((current) => {
        const next = new Set(current);
        for (const id of done) next.delete(id);
        return next;
      });
      if (result.skipped.length === 0) {
        pushToast({
          title: requeuedTitle(result.requeued.length),
          message: requeuedMessage(result.requeued.map((job) => job.queue)),
          color: "success",
        });
      } else {
        // Board 10: a persistent warning banner lists the skipped ids.
        // There is no toast for a partial result (the success toast stays).
        setPartial({
          requeued: result.requeued.length,
          skipped: result.skipped,
        });
      }
    } catch (error) {
      // The selection is kept so the user can try again.
      pushToast({
        title: deadLetterCopy.requestFailedTitle,
        message:
          error instanceof APIError
            ? error.message
            : deadLetterCopy.requestFailedFallback,
        color: "danger",
        role: "alert",
        duration: null,
      });
    } finally {
      inFlight.current = false;
      requeue.reset();
      setTarget(null);
    }
  }

  const kindOptions = uniqueKinds(items, kind);

  return (
    <Page
      title={deadLetterCopy.title}
      liveQueries={[query]}
      breadcrumb={[
        { label: "Postkeep", href: "/" },
        { label: deadLetterCopy.title, href: "/dead-letters" },
      ]}
    >
      <div className="list-page dead-letters">
        {staleError || loadError ? (
          <Banner
            tone="warning"
            title={
              staleError
                ? "Can't reach the API"
                : deadLetterCopy.loadFailedTitle
            }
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
              ? "Retrying every few seconds; lists may be stale."
              : query.error instanceof APIError
                ? query.error.message
                : "Please try again."}
          </Banner>
        ) : null}

        {partial ? (
          <Banner
            tone="warning"
            title={partialTitle(partial.requeued, partial.skipped.length)}
            action={
              <Button
                variant="ghost"
                size="small"
                onClick={() => setPartial(null)}
              >
                Dismiss
              </Button>
            }
          >
            <ul className="dead-letters__skips">
              {partial.skipped.map((skip) => (
                <li key={skip.id}>
                  job {skip.id} skipped: {skipReasonLabel(skip.reason)}.
                </li>
              ))}
            </ul>
          </Banner>
        ) : null}

        <p className="list-page__intro">{deadLetterCopy.intro}</p>

        {selected.length > 0 ? (
          <div
            className="dead-letters__bulk"
            role="region"
            aria-label="Bulk actions"
          >
            <p className="dead-letters__bulk-count" aria-live="polite">
              {selected.length} selected
            </p>
            <Button variant="ghost" size="small" onClick={clearSelection}>
              {deadLetterCopy.clearSelection}
            </Button>
            <p className="list-page__hint">{deadLetterCopy.bulkHint}</p>
            <Button
              className="dead-letters__bulk-action"
              disabled={pending}
              onClick={() => setTarget(selected)}
            >
              {requeueLabel(selected.length)}
            </Button>
          </div>
        ) : (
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
          </div>
        )}

        {isLoading && !loadError ? (
          <div className="list-page__loading" aria-busy="true">
            <Skeleton label="Loading dead letters" width="100%" height={36} />
            {Array.from({ length: 8 }, (_, index) => (
              <div
                className="list-page__skeleton-row dead-letters__skeleton-row"
                key={index}
              >
                {Array.from({ length: 9 }, (_, cell) => (
                  <Skeleton key={cell} width="100%" height={12} />
                ))}
              </div>
            ))}
          </div>
        ) : null}

        {loadError ? (
          <Table
            caption="Dead letter jobs"
            size="small"
            className="list-table"
          >
            <TableHeader>
              <TableRow>
                <TableHead className="dead-letters__check">
                  <Checkbox
                    aria-label="Select all jobs on this page"
                    checked={false}
                    disabled
                  />
                </TableHead>
                <TableHead>Job</TableHead>
                <TableHead>Kind</TableHead>
                <TableHead>Queue</TableHead>
                <TableHead>Attempts</TableHead>
                <TableHead>Reason</TableHead>
                <TableHead>Last error</TableHead>
                <TableHead>Died</TableHead>
                <TableHead>
                  <span className="visually-hidden">Actions</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {Array.from({ length: 8 }, (_, index) => (
                <TableRow key={index} aria-hidden="true">
                  {Array.from({ length: 9 }, (_, cell) => (
                    <TableCell key={cell}>
                      <Skeleton width="100%" height={12} />
                    </TableCell>
                  ))}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        ) : null}

        {!isLoading && !loadError && !query.isError && items.length === 0 ? (
          <div className="list-page__empty">
            <h2>{deadLetterCopy.emptyTitle}</h2>
            <p>{deadLetterCopy.emptyBody}</p>
            <Link className="dead-letters__link-button" to="/jobs">
              {deadLetterCopy.viewJobs}
            </Link>
          </div>
        ) : null}

        {!isLoading && items.length > 0 ? (
          <>
            <Table
              caption="Dead letter jobs"
              size="small"
              className="list-table"
            >
              <TableHeader>
                <TableRow>
                  <TableHead className="dead-letters__check">
                    <Checkbox
                      aria-label="Select all jobs on this page"
                      checked={allSelected}
                      indeterminate={someSelected}
                      disabled={pending}
                      onChange={(event) => toggleAll(event.target.checked)}
                    />
                  </TableHead>
                  <TableHead>Job</TableHead>
                  <TableHead>Kind</TableHead>
                  <TableHead>Queue</TableHead>
                  <TableHead>Attempts</TableHead>
                  <TableHead>Reason</TableHead>
                  <TableHead>Last error</TableHead>
                  <TableHead>Died</TableHead>
                  <TableHead>
                    <span className="visually-hidden">Actions</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((job) => {
                  const isSelected = selectedIds.has(job.id);
                  return (
                    <TableRow
                      key={job.id}
                      className={
                        isSelected ? "dead-letters__row--selected" : undefined
                      }
                    >
                      <TableCell className="dead-letters__check">
                        <Checkbox
                          aria-label={`Select job ${job.id}`}
                          checked={isSelected}
                          disabled={pending}
                          onChange={(event) =>
                            toggle(job.id, event.target.checked)
                          }
                        />
                      </TableCell>
                      <TableCell className="list-page__id">
                        job {job.id}
                      </TableCell>
                      <TableCell className="list-page__kind">
                        {job.kind}
                      </TableCell>
                      <TableCell className="list-page__mono">
                        {job.queue}
                      </TableCell>
                      <TableCell className="list-page__mono">
                        {job.attempt}/{job.max_attempts}
                      </TableCell>
                      <TableCell>
                        <StatusBadge
                          color={failureReasonColor(job.failure_reason)}
                        >
                          {failureReasonLabel(job.failure_reason)}
                        </StatusBadge>
                      </TableCell>
                      <TableCell>
                        {job.last_error ? (
                          <span
                            className="list-page__error dead-letters__error"
                            title={job.last_error}
                          >
                            {job.last_error}
                          </span>
                        ) : (
                          "—"
                        )}
                      </TableCell>
                      <TableCell className="list-page__muted">
                        <time
                          dateTime={job.updated_at}
                          title={formatAbsoluteTimestamp(job.updated_at)}
                        >
                          {formatRelative(job.updated_at)}
                        </time>
                      </TableCell>
                      <TableCell>
                        <Button
                          variant="ghost"
                          size="small"
                          aria-label={`Re-queue job ${job.id}`}
                          disabled={pending}
                          onClick={() => setTarget([job])}
                        >
                          {deadLetterCopy.requeue}
                        </Button>
                      </TableCell>
                    </TableRow>
                  );
                })}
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
                  onClick={goPrevious}
                >
                  Previous
                </Button>
                <Button
                  variant="secondary"
                  size="small"
                  disabled={!hasNext}
                  onClick={goNext}
                >
                  Next
                </Button>
              </div>
            </div>
          </>
        ) : null}
      </div>

      <Dialog
        open={target !== null}
        onClose={close}
        title={target ? confirmTitle(target) : ""}
        size="small"
        closeDisabled={pending}
      >
        {target ? (
          <>
            <p className="dead-letters__dialog-copy">
              {deadLetterCopy.confirmBody}
            </p>
            <p className="dead-letters__dialog-note">{nextRunsNote(target)}</p>
            <div className="dialog-actions">
              <Button variant="secondary" disabled={pending} onClick={close}>
                {deadLetterCopy.cancel}
              </Button>
              <Button
                disabled={pending}
                aria-busy={pending || undefined}
                onClick={() => void confirm()}
              >
                {pending ? deadLetterCopy.pending : requeueLabel(target.length)}
              </Button>
            </div>
          </>
        ) : null}
      </Dialog>
    </Page>
  );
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

export default DeadLettersPage;
