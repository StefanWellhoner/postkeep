import { Card, Flex, StatusBadge } from "../../components";
import { Page, StatsCard } from "../../containers";
import "./OverviewPage.css";

function OverviewPage() {
  return (
    <Page
      title="Overview"
      breadcrumb={[{ label: "Postkeep", href: "/" }]}
      aside={<StatusBadge color="success">Live</StatusBadge>}
    >
      <p>
        Live counts across the retained event log. Events are kept for 7 days
        (fixed).
      </p>
      <Flex direction="column" gap="medium">
        <Flex direction="row" justify="stretch" width="100%" gap="medium" wrap>
          <StatsCard
            title="Events"
            value={120065474574574754}
            change={120}
            onView={() => { }}
          />
          <StatsCard
            title="Failed jobs"
            value={123}
            change={120}
            onView={() => { }}
          />
          <StatsCard
            title="Running jobs"
            value={456}
            change={120}
            onView={() => { }}
          />
          <StatsCard
            title="Queues"
            value={789}
            change={120}
            onView={() => { }}
          />
        </Flex>
        <Card title={<Flex direction="row" justify="between" width="100%">
          <h3>Jobs by state</h3>
         <StatusBadge color="success">Live</StatusBadge>
        </Flex>} 
        size="small"></Card>
      </Flex>
    </Page>
  );
}

export default OverviewPage;
