import { useState } from "react";
import { useCountsQuery } from "../../api/query";
import { classNames } from "../../lib/classNames";
import "./LiveIndicator.css";
import type { LiveIndicatorProps } from "./LiveIndicator.types";
import { liveLabel, liveSpokenLabel, liveStatusFromQuery } from "./liveStatus";

function LiveIndicator({ status, onRefresh }: LiveIndicatorProps = {}) {
  const counts = useCountsQuery();
  const resolved = status ?? liveStatusFromQuery(counts);
  // Announce only once the chip has left Live, so first load is silent and a
  // recovery ("Live, 5 seconds") is spoken after a failure.
  const [hasLeftLive, setHasLeftLive] = useState(false);
  if (!hasLeftLive && (resolved === "stale" || resolved === "offline")) {
    setHasLeftLive(true);
  }

  return (
    <div
      className={classNames("live-indicator", `live-indicator--${resolved}`)}
    >
      <span className="live-indicator__dot" aria-hidden="true" />
      <span>{liveLabel(resolved)}</span>
      <span className="visually-hidden" aria-live="polite" aria-atomic="true">
        {hasLeftLive ? liveSpokenLabel(resolved) : ""}
      </span>
      {onRefresh && (resolved === "offline" || resolved === "stale") ? (
        <button
          type="button"
          className="live-indicator__refresh"
          onClick={onRefresh}
        >
          Refresh
        </button>
      ) : null}
    </div>
  );
}

export default LiveIndicator;
