import { useRef, useState } from "react";
import { Banner, Button, Dialog } from "../../components";
import {
  APIError,
  receivedAfterISO,
  type BulkReplayFilter,
  type ReceivedPreset,
} from "../../api/client";
import {
  useBulkReplayDryRunMutation,
  useBulkReplayMutation,
} from "../../api/query";
import { useToast } from "../../hooks/useToast";
import {
  bulkReplayCopy,
  bulkReplaySuccess,
  confirmLabel,
  overLimit,
  replayingLabel,
  willReplay,
} from "./bulkReplayCopy";
import "./BulkReplayAction.css";

type Props = {
  input: string;
  received: ReceivedPreset | "";
  hasFailedJobs: boolean;
};

function errorMessage(error: unknown, fallback: string): string {
  return error instanceof APIError ? error.message : fallback;
}

/** Events-page action for PK-52: a dry run counts the events the current
 * filters match, the dialog asks to confirm, then POST /api/events/replay
 * replays them. The time window is fixed when the dialog opens so events
 * arriving meanwhile are not added between the count and the run. */
function BulkReplayAction({ input, received, hasFailedJobs }: Props) {
  const dryRun = useBulkReplayDryRunMutation();
  const run = useBulkReplayMutation();
  const { pushToast } = useToast();
  const [open, setOpen] = useState(false);
  const [filter, setFilter] = useState<BulkReplayFilter>({});
  const triggerRef = useRef<HTMLButtonElement>(null);
  const inFlight = useRef(false);
  const pending = run.isPending;
  const counted = dryRun.data;
  const canConfirm =
    counted !== undefined && counted.matched > 0 && !counted.over_limit;

  function openDialog() {
    const now = Date.now();
    const next: BulkReplayFilter = {
      input: input || undefined,
      receivedAfter: received ? receivedAfterISO(received, now) : undefined,
      receivedBefore: new Date(now).toISOString(),
      hasFailedJobs: hasFailedJobs || undefined,
    };
    setFilter(next);
    run.reset();
    dryRun.reset();
    dryRun.mutate(next);
    setOpen(true);
  }

  function close() {
    if (pending) return;
    setOpen(false);
    triggerRef.current?.focus();
  }

  async function confirm() {
    if (inFlight.current || !canConfirm) return;
    inFlight.current = true;
    try {
      const res = await run.mutateAsync(filter);
      pushToast({
        title: bulkReplayCopy.successTitle,
        message: bulkReplaySuccess(res.replayed, res.jobs, res.skipped),
        color: "success",
      });
    } catch (error) {
      pushToast({
        title: bulkReplayCopy.failedTitle,
        message:
          error instanceof APIError
            ? error.status === 409
              ? bulkReplayCopy.alreadyRunning
              : error.message
            : bulkReplayCopy.runNetwork,
        color: error instanceof APIError ? "danger" : "neutral",
        role: "alert",
        duration: null,
      });
    } finally {
      inFlight.current = false;
      setOpen(false);
      triggerRef.current?.focus();
    }
  }

  return (
    <>
      <Button
        ref={triggerRef}
        variant="secondary"
        size="small"
        onClick={openDialog}
      >
        {bulkReplayCopy.button}
      </Button>
      <Dialog
        open={open}
        onClose={close}
        title={bulkReplayCopy.title}
        size="small"
        closeDisabled={pending}
      >
        <div aria-live="polite">
          {dryRun.isPending ? (
            <p className="bulk-replay__copy">{bulkReplayCopy.counting}</p>
          ) : null}
          {dryRun.isError ? (
            <Banner tone="danger" title={bulkReplayCopy.countFailed}>
              {errorMessage(dryRun.error, bulkReplayCopy.network)}
            </Banner>
          ) : null}
          {counted && counted.matched === 0 ? (
            <p className="bulk-replay__copy">{bulkReplayCopy.noMatch}</p>
          ) : null}
          {counted && counted.over_limit ? (
            <Banner tone="warning" title={bulkReplayCopy.overLimitTitle}>
              {overLimit(counted.matched, counted.max)}
            </Banner>
          ) : null}
          {canConfirm && !pending ? (
            <p className="bulk-replay__copy">
              <strong>{willReplay(counted.matched)}</strong>
            </p>
          ) : null}
          {canConfirm && pending ? (
            <p className="bulk-replay__copy">
              {replayingLabel(counted.matched)}
            </p>
          ) : null}
        </div>
        {pending ? (
          <progress
            className="bulk-replay__progress"
            aria-label={bulkReplayCopy.button}
          />
        ) : null}
        {canConfirm ? (
          <p className="bulk-replay__hint">{bulkReplayCopy.explain}</p>
        ) : null}
        <div className="bulk-replay__actions">
          <Button variant="secondary" disabled={pending} onClick={close}>
            {bulkReplayCopy.cancel}
          </Button>
          {canConfirm ? (
            <Button
              disabled={pending}
              aria-busy={pending || undefined}
              onClick={() => void confirm()}
            >
              {pending
                ? replayingLabel(counted.matched)
                : confirmLabel(counted.matched)}
            </Button>
          ) : null}
        </div>
      </Dialog>
    </>
  );
}

export default BulkReplayAction;
