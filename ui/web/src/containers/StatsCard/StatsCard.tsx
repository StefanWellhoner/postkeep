import { Link } from "react-router";
import { Card } from "../../components";
import { formatCount } from "../../lib/format";
import "./StatsCard.css";
import type { StatsCardProps } from "./StatsCard.types";

function StatsCard({
  title,
  value,
  description,
  to,
  linkLabel = "View →",
}: StatsCardProps) {
  const displayValue = typeof value === "number" ? formatCount(value) : value;

  return (
    <Card size="small" className="stats-card">
      <p className="stats-card__title">{title}</p>
      <p className="stats-card__value">{displayValue}</p>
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
