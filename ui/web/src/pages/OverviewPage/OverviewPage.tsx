import { Card, Flex, StatusBadge } from "../../components";
import { Page, StatsCard } from "../../containers";
import "./OverviewPage.css";

function OverviewPage() {
  return (
    <Page
      title="Overview"
      breadcrumb={[{ label: "Postkeep", href: "/" }]}
      aside={<StatusBadge color="warning">Provisional</StatusBadge>}
    >
      <p>
        Mock counts across the retained event log. Events are kept for 7 days
        (fixed). No live data is connected.
      </p>
      <Flex direction="column" gap="medium">
        <Flex direction="row" justify="stretch" width="100%" gap="medium" wrap>
          <StatsCard title="Events · 24h" value={1284} />
          <StatsCard title="Failed jobs" value={123} />
          <StatsCard title="Running jobs" value={456} />
          <StatsCard title="Queues" value={789} />
        </Flex>
        <Card
          title="Jobs by state"
          actions={<StatusBadge color="warning">Provisional</StatusBadge>}
          size="small"
        >
          <p>
            Mock preview. Job state data will be connected in a later slice.
          </p>
        </Card>
      </Flex>
    </Page>
  );
}
export default OverviewPage;
