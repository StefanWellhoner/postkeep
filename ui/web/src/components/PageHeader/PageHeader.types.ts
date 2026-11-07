export type PageHeaderCrumb = {
  label: string;
  href: string;
};

export type PageHeaderProps = Omit<
  React.ComponentPropsWithRef<"header">,
  "title"
> & {
  title: React.ReactNode;
  breadcrumb?: PageHeaderCrumb[];
  /** Trailing slot for status, actions, or other page chrome. */
  aside?: React.ReactNode;
};
