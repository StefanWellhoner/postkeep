import { useRef, useState } from "react";
import { Button, Dialog } from "../../components";
import { APIError } from "../../api/client";
import { useReplayEventMutation } from "../../api/query";
import { useToast } from "../../hooks/useToast";
import { formatAbsoluteTimestamp, isWithinRetention } from "../../lib/format";
import { replayCopy, replaySuccessMessage } from "./replayCopy";

function failureReason(error: unknown): string {
  if (error instanceof APIError) {
    if (error.status === 404) {
      return replayCopy.missing;
    }
    return error.message;
  }
  return replayCopy.network;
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
  const replayable = isWithinRetention(createdAt);
  const pending = replay.isPending;

  function close() {
    if (pending) return;
    setOpen(false);
    triggerRef.current?.focus();
  }

  async function confirm() {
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
      pushToast({
        title: replayCopy.failedTitle,
        message: failureReason(error),
        color: "neutral",
        role: "alert",
        duration: null,
      });
    } finally {
      replay.reset();
      setOpen(false);
      triggerRef.current?.focus();
    }
  }

  return (
    <>
      <Button
        ref={triggerRef}
        disabled={!replayable || pending}
        aria-busy={pending || undefined}
        title={replayable ? undefined : replayCopy.outsideRetention}
        aria-describedby={
          replayable ? undefined : `replay-retention-${eventId}`
        }
        onClick={() => setOpen(true)}
      >
        {replayCopy.button}
      </Button>
      {replayable ? null : (
        <span id={`replay-retention-${eventId}`} className="visually-hidden">
          {replayCopy.outsideRetention}
        </span>
      )}
      <Dialog
        open={open}
        onClose={close}
        title={replayCopy.confirmTitle}
        size="small"
        className="replay-dialog"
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
          <Button
            disabled={pending}
            aria-busy={pending || undefined}
            onClick={() => void confirm()}
          >
            {pending ? (
              <>
                <span className="retry-spinner" aria-hidden="true" />
                {replayCopy.pending}
              </>
            ) : (
              replayCopy.button
            )}
          </Button>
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

export default ReplayEventAction;
