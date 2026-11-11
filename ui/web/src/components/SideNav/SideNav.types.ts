export type SideNavItem = {
  label: string;
  to: string;
  count?: string;
  end?: boolean;
};

export type SideNavSection = {
  label?: string;
  items: SideNavItem[];
};

export type SideNavProps = Omit<React.ComponentPropsWithRef<"nav">, "title"> & {
  title: React.ReactNode;
  subtitle?: React.ReactNode;
  sections: SideNavSection[];
  footerLinks?: SideNavItem[];
  connection?: React.ReactNode;
  meta?: React.ReactNode;
  detail?: React.ReactNode;
};
