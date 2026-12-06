import "./ReceivedCount.css";

export type ReceivedCountProps = {
  /** Redeliveries folded into the event; the delivery count is this + 1. */
  duplicateCount?: number;
  className?: string;
};

/**
 * "Received Nx" for an event delivered more than once. Renders nothing for a
 * single delivery, so there is no flag and no empty placeholder.
 */
export default function ReceivedCount({
  duplicateCount = 0,
  className,
}: ReceivedCountProps) {
  const deliveries = duplicateCount + 1;
  if (deliveries <= 1) return null;
  const classes = ["received-count", className].filter(Boolean).join(" ");
  return (
    <span className={classes}>
      <span aria-hidden="true">Received {deliveries}x</span>
      <span className="visually-hidden">Received {deliveries} times</span>
    </span>
  );
}
