import { Link } from "react-router";
import { classNames } from "../../lib/classNames";
import "./PageHeader.css";
import type { PageHeaderProps } from "./PageHeader.types";

function PageHeader({
  title,
  breadcrumb,
  aside,
  className,
  ...props
}: PageHeaderProps) {
  return (
    <header {...props} className={classNames("page-header", className)}>
      <div className="page-header__main">
        {breadcrumb && breadcrumb.length > 0 ? (
          <nav className="page-header__breadcrumb" aria-label="Breadcrumb">
            <ol className="page-header__crumbs">
              {breadcrumb.map((item, index) => (
                <li className="page-header__crumb" key={item.href}>
                  {index > 0 ? (
                    <span className="page-header__separator" aria-hidden="true">
                      /
                    </span>
                  ) : null}
                  <Link className="page-header__link" to={item.href}>
                    {item.label}
                  </Link>
                </li>
              ))}
            </ol>
          </nav>
        ) : null}
        <h1 className="page-header__title">{title}</h1>
      </div>
      {aside ? <div className="page-header__aside">{aside}</div> : null}
    </header>
  );
}

export default PageHeader;
