import { Card } from "../../components";
import "./StatsCard.css";
import type { StatsCardProps } from "./StatsCard.types";

function StatsCard({ title, value }: StatsCardProps) {
  return (
    <Card size="small" className="stats-card">
      <p className="stats-card__title">{title}</p>
      <p className="stats-card__value">{value}</p>
    </Card>
  );
}
export default StatsCard;
