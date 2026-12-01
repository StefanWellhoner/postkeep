import type { LiveQueryLike } from "../../components/LiveIndicator";
import type { PageHeaderCrumb } from "../../components/PageHeader";

export type PageProps = {
  title: React.ReactNode;
  breadcrumb?: PageHeaderCrumb[];
  aside?: React.ReactNode;
  centerContent?: boolean;
  /** Polled queries from the active page, used to drive the Live chip. */
  liveQueries?: LiveQueryLike[];
  /**
   * Keep the Live chip visible in its Offline state on a first-load failure
   * (PK-99). List pages still hide it while the first-load error banner shows
   * (PK-91).
   */
  showOfflineChip?: boolean;
  children: React.ReactNode;
};
