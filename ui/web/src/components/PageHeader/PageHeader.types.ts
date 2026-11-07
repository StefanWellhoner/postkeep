export type PageHeaderCrumb = {
  label: string;
  href: string;
};

export type PageHeaderProps = React.ComponentPropsWithRef<"header"> & {
  title: React.ReactNode;
  breadcrumb?: PageHeaderCrumb[];
  /** Trailing slot for status, actions, or other page chrome. */
  aside?: React.ReactNode;
};
