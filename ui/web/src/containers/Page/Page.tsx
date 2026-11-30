import { LiveIndicator, PageHeader } from "../../components";
import { resolvePageLive } from "../../components/LiveIndicator";
import { useCountsQuery } from "../../api/query";
import { classNames } from "../../lib/classNames";
import "./Page.css";
import type { PageProps } from "./Page.types";

function Page({
  title,
  breadcrumb,
  aside,
  centerContent = false,
  liveQueries,
  showOfflineChip = false,
  children,
}: PageProps) {
  const counts = useCountsQuery();
  const { status, hideChip } = resolvePageLive(liveQueries ?? [], counts);
  const showChip = showOfflineChip || !hideChip;

  return (
    <div className="page">
      <PageHeader
        title={title}
        breadcrumb={breadcrumb}
        aside={
          <div className="page__aside">
            {aside}
            {showChip ? <LiveIndicator status={status} /> : null}
          </div>
        }
      />
      <div
        className={classNames(
          "page__content",
          centerContent && "page__content--center",
        )}
      >
        {children}
      </div>
    </div>
  );
}

export default Page;
