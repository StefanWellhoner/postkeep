import { LiveIndicator, PageHeader } from "../../components";
import { classNames } from "../../lib/classNames";
import "./Page.css";
import type { PageProps } from "./Page.types";

function Page({
  title,
  breadcrumb,
  aside,
  centerContent = false,
  children,
}: PageProps) {
  return (
    <div className="page">
      <PageHeader
        title={title}
        breadcrumb={breadcrumb}
        aside={
          <div className="page__aside">
            {aside}
            <LiveIndicator />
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
