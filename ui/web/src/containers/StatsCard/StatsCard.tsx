import { Button, Card, Flex } from "../../components";
import "./StatsCard.css";
import type { StatsCardProps } from "./StatsCard.types";

function StatsCard({ title, value, change, onView }: StatsCardProps) {
  return (
    <Card size="small" className="stats-card">
      <p className="stats-card__title">{title}</p>
      <p className="stats-card__value" title={value?.toString()}>
        {value}
      </p>
      <Flex
        direction="row"
        justify="between"
        align="center"
        width="100%"
        className="stats-card__footer"
      >
        <small>{change}</small>
        <Button variant="ghost" size="small" onClick={onView}>
          View
        </Button>
      </Flex>
    </Card>
  );
}

export default StatsCard;
