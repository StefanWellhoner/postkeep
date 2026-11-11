import { useLocation, useNavigate } from "react-router";
import { Button, Flex } from "../../components";
import { Page } from "../../containers";
import "./NotFoundPage.css";

function NotFoundPage() {
  const navigate = useNavigate();
  const location = useLocation();
  const requested = `${location.pathname}${location.search}`;

  return (
    <Page
      title="Page not found"
      breadcrumb={[{ label: "Postkeep", href: "/" }]}
      centerContent
    >
      <Flex direction="column" gap="medium" align="center">
        <Flex direction="column" gap="small" align="center">
          <p className="not-found-page__title">404</p>
          <p className="not-found-page__subtitle">Page not found</p>
        </Flex>
        <p className="not-found-page__description">
          There&apos;s nothing at this address in Postkeep. It may have moved,
          or the link is mistyped.
        </p>
        <p className="not-found-page__chip">
          Requested <code>{requested}</code>
        </p>
        <Flex>
          <Button onClick={() => navigate("/")}>Go to Overview</Button>
          <Button variant="secondary" onClick={() => navigate("/events")}>
            View events
          </Button>
        </Flex>
      </Flex>
    </Page>
  );
}

export default NotFoundPage;
