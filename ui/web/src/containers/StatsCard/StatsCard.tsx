import { Link } from "react-router";
import { Card } from "../../components";
import { classNames } from "../../lib/classNames";
import { formatCount } from "../../lib/format";
import "./StatsCard.css";
import type { StatsCardProps } from "./StatsCard.types";

function StatsCard({
  title,
  value,
  description,
  to,
  linkLabel = "View →",
  tone,
}: StatsCardProps) {
  const displayValue = typeof value === "number" ? formatCount(value) : value;

  return (
    <Card size="small" className="stats-card">
      <p className="stats-card__title">{title}</p>
      <p
        aria-live="polite"
        className={classNames(
          "stats-card__value",
          tone === "danger" && "stats-card__value--danger",
        )}
      >
        {displayValue}
      </p>
      {description || to ? (
        <div className="stats-card__footer">
          {description ? (
            <p className="stats-card__description">{description}</p>
          ) : null}
          {to ? (
            <Link className="stats-card__link" to={to}>
              {linkLabel}
            </Link>
          ) : null}
        </div>
      ) : null}
    </Card>
  );
}
export default StatsCard;
