import { classNames } from "../../lib/classNames";
import "./Banner.css";
import type { BannerProps } from "./Banner.types";

function Banner({
  tone = "info",
  title,
  action,
  className,
  children,
  ...props
}: BannerProps) {
  return (
    <div
      {...props}
      className={classNames("banner", `banner--${tone}`, className)}
      role={
        props.role ??
        (tone === "danger" || tone === "warning" ? "alert" : "status")
      }
    >
      <div className="banner__main">
        <p className="banner__title">{title}</p>
        {children ? <div className="banner__body">{children}</div> : null}
      </div>
      {action ? <div className="banner__action">{action}</div> : null}
    </div>
  );
}

export default Banner;
