import { useCountsQuery } from "../../api/query";
import { classNames } from "../../lib/classNames";
import "./LiveIndicator.css";
import type { LiveIndicatorProps } from "./LiveIndicator.types";
import { liveLabel, liveStatusFromQuery } from "./liveStatus";

function LiveIndicator({ status, onRefresh }: LiveIndicatorProps = {}) {
  const counts = useCountsQuery();
  const resolved = status ?? liveStatusFromQuery(counts);

  return (
    <div
      className={classNames("live-indicator", `live-indicator--${resolved}`)}
    >
      <span className="live-indicator__dot" aria-hidden="true" />
      <span>{liveLabel(resolved)}</span>
      {onRefresh && (resolved === "offline" || resolved === "reconnecting") ? (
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
