export type StatsCardProps = {
  title: string;
  value: number | string;
  description?: React.ReactNode;
  to?: string;
  linkLabel?: string;
  tone?: "danger";
};
