import type { PageHeaderCrumb } from "../../components/PageHeader";

export type PageProps = {
  title: React.ReactNode;
  breadcrumb?: PageHeaderCrumb[];
  aside?: React.ReactNode;
  centerContent?: boolean;
  children: React.ReactNode;
};
