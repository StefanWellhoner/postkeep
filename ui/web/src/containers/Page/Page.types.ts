import type { LiveQueryLike } from "../../components/LiveIndicator";
import type { PageHeaderCrumb } from "../../components/PageHeader";

export type PageProps = {
  title: React.ReactNode;
  breadcrumb?: PageHeaderCrumb[];
  aside?: React.ReactNode;
  centerContent?: boolean;
  /** Polled queries from the active page, used to drive the Live chip. */
  liveQueries?: LiveQueryLike[];
  children: React.ReactNode;
};
