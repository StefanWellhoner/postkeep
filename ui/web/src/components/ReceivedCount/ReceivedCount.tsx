import StatusBadge from "../StatusBadge";

export type ReceivedCountProps = {
  /** Redeliveries folded into the event; the delivery count is this + 1. */
  duplicateCount?: number;
  className?: string;
};

function formatDeliveries(count: number): string {
  return count.toLocaleString("en-US");
}

/**
 * "Received N×" for an event delivered more than once. Renders nothing for a
 * single delivery, so there is no flag and no empty placeholder.
 */
export default function ReceivedCount({
  duplicateCount = 0,
  className,
}: ReceivedCountProps) {
  const deliveries = duplicateCount + 1;
  if (deliveries <= 1) return null;
  const formatted = formatDeliveries(deliveries);
  const label = `Received ${formatted} times`;
  return (
    <StatusBadge
      color="neutral"
      icon="none"
      className={className}
      title={label}
    >
      <span aria-hidden="true">Received {formatted}×</span>
      <span className="visually-hidden">{label}</span>
    </StatusBadge>
  );
}
