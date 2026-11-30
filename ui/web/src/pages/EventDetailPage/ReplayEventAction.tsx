import { useRef, useState } from "react";
import type { ToastColor } from "../../components/Toast/Toast.types";
import { Button, Dialog } from "../../components";
import { APIError } from "../../api/client";
import { useReplayEventMutation } from "../../api/query";
import { useToast } from "../../hooks/useToast";
import { formatAbsoluteTimestamp, isWithinRetention } from "../../lib/format";
import { replayCopy, replaySuccessMessage } from "./replayCopy";

function failure(error: unknown): { reason: string; color: ToastColor } {
  if (error instanceof APIError) {
    if (error.status === 404) {
      return { reason: replayCopy.missing, color: "danger" };
    }
    return { reason: error.message, color: "danger" };
  }
  return { reason: replayCopy.network, color: "neutral" };
}

/** The page-header Replay action: confirm, POST /api/events/{id}/replay,
 * then report the outcome as a toast. The timeline query is invalidated on
 * success so the new Replay #n group appears. */
function ReplayEventAction({
  eventId,
  createdAt,
}: {
  eventId: number;
  createdAt: string;
}) {
  const replay = useReplayEventMutation();
  const { pushToast } = useToast();
  const [open, setOpen] = useState(false);
  const triggerRef = useRef<HTMLButtonElement>(null);
  // Set synchronously on the first confirm so a double-click cannot POST
  // twice before React re-renders the disabled pending state.
  const inFlight = useRef(false);
  const replayable = isWithinRetention(createdAt);
  const pending = replay.isPending;

  function close() {
    if (pending) return;
    setOpen(false);
    triggerRef.current?.focus();
  }

  async function confirm() {
    if (inFlight.current) return;
    inFlight.current = true;
    try {
      const result = await replay.mutateAsync(eventId);
      const count = result.jobs.length;
      pushToast(
        count > 0
          ? {
              title: replayCopy.successTitle,
              message: replaySuccessMessage(count),
              color: "success",
            }
          : {
              title: replayCopy.noMatchTitle,
              message: replayCopy.noMatch,
              color: "warning",
            },
      );
    } catch (error) {
      const { reason, color } = failure(error);
      pushToast({
        title: replayCopy.failedTitle,
        message: reason,
        color,
        role: "alert",
        duration: null,
      });
    } finally {
      inFlight.current = false;
      replay.reset();
      setOpen(false);
      triggerRef.current?.focus();
    }
  }

  return (
    <>
      {replayable ? null : (
        <span
          id={`replay-retention-${eventId}`}
          className="replay-retention-note"
        >
          {replayCopy.outsideRetention}
        </span>
      )}
      <Button
        ref={triggerRef}
        disabled={pending || undefined}
        aria-disabled={!replayable || pending || undefined}
        aria-busy={pending || undefined}
        aria-describedby={
          replayable ? undefined : `replay-retention-${eventId}`
        }
        onClick={() => {
          if (!replayable || pending) return;
          setOpen(true);
        }}
      >
        <ReplayIcon />
        {replayCopy.button}
      </Button>
      <Dialog
        open={open}
        onClose={close}
        title={replayCopy.confirmTitle}
        size="small"
        className="replay-dialog"
        closeDisabled={pending}
      >
        <p className="replay-dialog__copy">
          Replay sends event <code>{eventId}</code> through the{" "}
          <strong>current</strong> routing rules and creates fresh jobs. The
          original jobs and attempts stay untouched.
        </p>
        <p className="replay-dialog__hint">
          Rules may have changed since this event arrived on{" "}
          {formatAbsoluteTimestamp(createdAt)}.
        </p>
        <div className="replay-dialog__actions">
          <Button variant="secondary" disabled={pending} onClick={close}>
            {replayCopy.cancel}
          </Button>
          {pending ? (
            <Button
              variant="secondary"
              className="retry-pending__button"
              disabled
              aria-busy="true"
            >
              <span className="retry-spinner" aria-hidden="true" />
              {replayCopy.pending}
            </Button>
          ) : (
            <Button onClick={() => void confirm()}>{replayCopy.button}</Button>
          )}
        </div>
        {pending ? (
          <span className="visually-hidden" aria-live="polite">
            {replayCopy.pending}
          </span>
        ) : null}
      </Dialog>
    </>
  );
}

function ReplayIcon() {
  return (
    <svg viewBox="0 0 16 16" width="16" height="16" aria-hidden="true">
      <path
        fill="none"
        stroke="currentColor"
        strokeWidth="1.5"
        strokeLinecap="round"
        strokeLinejoin="round"
        d="M3.2 7.2a4.8 4.8 0 1 0 1.5-3.5M3.2 2.8v3.2h3.2"
      />
    </svg>
  );
}

export default ReplayEventAction;
