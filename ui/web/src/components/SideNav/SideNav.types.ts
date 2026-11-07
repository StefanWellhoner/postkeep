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

export type SideNavProps = React.ComponentPropsWithRef<"nav"> & {
  title: React.ReactNode;
  subtitle?: React.ReactNode;
  sections: SideNavSection[];
  footerLinks?: SideNavItem[];
  meta?: React.ReactNode;
  detail?: React.ReactNode;
};
