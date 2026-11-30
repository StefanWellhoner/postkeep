import { useState } from "react";
import {
  Banner,
  Button,
  Dialog,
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
  usePauseQueueMutation,
  useQueuesQuery,
  useResumeQueueMutation,
} from "../../api/query";
import type { QueueListItem } from "../../api/schemas";
import { formatCount, formatRange, formatTimestamp } from "../../lib/format";
import { PAGE_FETCH_LIMIT, PAGE_SIZE, paginate } from "../../lib/page";
import { useCursorPages } from "../../lib/useCursorPages";
import { useToast } from "../../hooks/useToast";
import "../listPage.css";

type ConfirmAction = {
  type: "pause" | "resume";
  queue: QueueListItem;
};

function QueuesPage() {
  const pages = useCursorPages();
  const counts = useCountsQuery();
  const queuesQuery = useQueuesQuery({
    limit: PAGE_FETCH_LIMIT,
    after: pages.cursor,
  });
  const pause = usePauseQueueMutation();
  const resume = useResumeQueueMutation();
  const { pushToast } = useToast();
  const [confirm, setConfirm] = useState<ConfirmAction | undefined>();

  const { items, hasNext } = paginate(queuesQuery.data?.queues ?? []);
  const start = items.length === 0 ? 0 : pages.pageIndex * PAGE_SIZE + 1;
  const end = pages.pageIndex * PAGE_SIZE + items.length;
  const isLoading = queuesQuery.isPending && !queuesQuery.data;
  const loadError = isPollFailing(queuesQuery) && !queuesQuery.data;
  const staleError = isPollFailing(queuesQuery) && Boolean(queuesQuery.data);
  const paused = items.filter((queue) => queue.paused);
  const pending = pause.isPending || resume.isPending;
  const actionError = confirm?.type === "pause" ? pause.error : resume.error;

  async function applyConfirm() {
    if (!confirm) return;
    try {
      if (confirm.type === "pause") {
        await pause.mutateAsync(confirm.queue.name);
        pushToast({
          title: `Paused ${confirm.queue.name}`,
          message: "No new jobs will be claimed from this queue.",
          color: "success",
        });
      } else {
        await resume.mutateAsync(confirm.queue.name);
        pushToast({
          title: `Resumed ${confirm.queue.name}`,
          message: "Waiting jobs are eligible to run again.",
          color: "success",
        });
      }
      setConfirm(undefined);
    } catch {
      // The dialog shows the error; keep it open so the operator can retry.
    }
  }

  return (
    <Page
      title="Queues"
      liveQueries={[queuesQuery]}
      breadcrumb={[
        { label: "Postkeep", href: "/" },
        { label: "Queues", href: "/queues" },
      ]}
    >
      <div className="list-page">
        <p className="list-page__intro">
          Queues come from config or the library API. Pause stops new jobs from
          being claimed; jobs already running finish.
        </p>

        {staleError || loadError ? (
          <Banner
            tone="warning"
            title={staleError ? "Can't reach the API" : "Couldn't load queues"}
            action={
              <Button
                variant="ghost"
                size="small"
                onClick={() => void queuesQuery.refetch()}
              >
                Refresh now
              </Button>
            }
          >
            {staleError
              ? "Retrying every few seconds; lists may be stale."
              : queuesQuery.error instanceof APIError
                ? queuesQuery.error.message
                : "Please try again."}
          </Banner>
        ) : null}

        {paused.map((queue) => (
          <Banner
            key={queue.id}
            tone="info"
            title={`${queue.name} is paused`}
            action={
              <Button
                size="small"
                onClick={() => setConfirm({ type: "resume", queue })}
              >
                Resume
              </Button>
            }
          >
            Paused {formatTimestamp(queue.updated_at)}.{" "}
            {formatCount(queue.depth)} waiting job{queue.depth === 1 ? "" : "s"}{" "}
            will run when resumed.
          </Banner>
        ))}

        {isLoading && !loadError ? (
          <div className="list-page__loading" aria-busy="true">
            <Skeleton label="Loading queues" width="100%" height={36} />
            {Array.from({ length: 4 }, (_, index) => (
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
            <h2>No queues yet</h2>
            <p>
              Queues appear here when jobs are enqueued or when they are created
              in config.
            </p>
          </div>
        ) : null}

        {!isLoading && items.length > 0 ? (
          <>
            <Table caption="Queues" size="small" className="list-table">
              <TableHeader>
                <TableRow>
                  <TableHead>Queue</TableHead>
                  <TableHead>State</TableHead>
                  <TableHead align="end">Waiting</TableHead>
                  <TableHead align="end">Running</TableHead>
                  <TableHead align="end">Failed</TableHead>
                  <TableHead className="list-page__actions">
                    <span className="visually-hidden">Actions</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((queue) => (
                  <TableRow key={queue.id}>
                    <TableCell className="list-page__input">
                      {queue.name}
                    </TableCell>
                    <TableCell>
                      {queue.paused ? (
                        <StatusBadge color="paused" icon="pause">
                          Paused
                        </StatusBadge>
                      ) : (
                        <StatusBadge color="success">Active</StatusBadge>
                      )}
                    </TableCell>
                    <TableCell align="end">
                      {formatCount(queue.depth)}
                    </TableCell>
                    <TableCell align="end">
                      {formatCount(queue.running)}
                    </TableCell>
                    <TableCell align="end">
                      <span
                        className={
                          queue.failed > 0 ? "queues-page__failed" : undefined
                        }
                      >
                        {formatCount(queue.failed)}
                      </span>
                    </TableCell>
                    <TableCell className="list-page__actions">
                      {queue.paused ? (
                        <Button
                          size="small"
                          onClick={() => setConfirm({ type: "resume", queue })}
                        >
                          Resume
                        </Button>
                      ) : (
                        <Button
                          variant="secondary"
                          size="small"
                          onClick={() => setConfirm({ type: "pause", queue })}
                        >
                          Pause
                        </Button>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
            <div className="list-page__pagination">
              <p className="list-page__meta" aria-live="polite">
                {formatRange(start, end, counts.data?.queues)}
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
                    if (last) pages.next(last.name);
                  }}
                >
                  Next
                </Button>
              </div>
            </div>
            <p className="list-page__hint">
              Depth and running counts update live. Pause and resume ask for
              confirmation.
            </p>
          </>
        ) : null}
      </div>

      <Dialog
        open={Boolean(confirm)}
        onClose={() => {
          if (!pending) setConfirm(undefined);
        }}
        title={
          confirm
            ? confirm.type === "pause"
              ? `Pause queue “${confirm.queue.name}”?`
              : `Resume queue “${confirm.queue.name}”?`
            : "Confirm"
        }
        size="small"
      >
        {confirm?.type === "pause" ? (
          <p>
            No new jobs will be claimed from {confirm.queue.name} until you
            resume it. {formatCount(confirm.queue.running)} running job
            {confirm.queue.running === 1 ? "" : "s"} will finish normally;{" "}
            {formatCount(confirm.queue.depth)} waiting job
            {confirm.queue.depth === 1 ? "" : "s"} stay queued.
          </p>
        ) : (
          <p>
            Jobs waiting on {confirm?.queue.name} will be eligible to run again.
          </p>
        )}
        {actionError ? (
          <p className="list-page__error" role="alert">
            {actionError instanceof APIError
              ? actionError.message
              : "The request failed. Please try again."}
          </p>
        ) : null}
        <div className="dialog-actions">
          <Button
            variant="secondary"
            disabled={pending}
            onClick={() => setConfirm(undefined)}
          >
            Cancel
          </Button>
          <Button disabled={pending} onClick={() => void applyConfirm()}>
            {confirm?.type === "resume" ? "Resume queue" : "Pause queue"}
          </Button>
        </div>
      </Dialog>
    </Page>
  );
}

export default QueuesPage;
