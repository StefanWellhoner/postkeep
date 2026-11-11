export type BannerTone = "info" | "warning" | "danger" | "success";

export type BannerProps = React.ComponentPropsWithRef<"div"> & {
  tone?: BannerTone;
  title: React.ReactNode;
  action?: React.ReactNode;
};
