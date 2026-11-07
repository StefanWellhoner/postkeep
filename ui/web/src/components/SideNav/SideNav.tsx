import { useId } from "react";
import StatusBadge from "../StatusBadge";
import { NavLink } from "react-router";
import { classNames } from "../../lib/classNames";
import "./SideNav.css";
import type {
  SideNavItem,
  SideNavProps,
  SideNavSection,
} from "./SideNav.types";

function SideNavLinks({
  items,
  "aria-labelledby": ariaLabelledBy,
}: {
  items: SideNavItem[];
  "aria-labelledby"?: string;
}) {
  return (
    <ul className="side-nav__list" aria-labelledby={ariaLabelledBy}>
      {items.map((item) => (
        <li className="side-nav__item" key={item.to}>
          <NavLink className="side-nav__link" to={item.to} end={item.end}>
            <span className="side-nav__icon" aria-hidden="true" />
            <span className="side-nav__text">{item.label}</span>
            {item.count ? (
              <span className="side-nav__count">{item.count}</span>
            ) : null}
          </NavLink>
        </li>
      ))}
    </ul>
  );
}

function SideNavSectionBlock({
  section,
  headingId,
}: {
  section: SideNavSection;
  headingId: string;
}) {
  return (
    <div className="side-nav__section">
      {section.label ? (
        <p className="side-nav__heading" id={headingId}>
          {section.label}
        </p>
      ) : null}
      <SideNavLinks
        items={section.items}
        aria-labelledby={section.label ? headingId : undefined}
      />
    </div>
  );
}

function SideNav({
  title,
  subtitle,
  sections,
  footerLinks,
  meta,
  detail,
  className,
  ...props
}: SideNavProps) {
  const baseId = useId();

  return (
    <nav
      {...props}
      className={classNames("side-nav", className)}
      aria-label={props["aria-label"] ?? "Primary"}
    >
      <div className="side-nav__brand">
        <span className="side-nav__mark" aria-hidden="true">
          <span className="side-nav__mark-bar" />
          <span className="side-nav__mark-dot" />
        </span>
        <div className="side-nav__identity">
          <p className="side-nav__title">{title}</p>
          {subtitle ? <p className="side-nav__subtitle">{subtitle}</p> : null}
        </div>
      </div>
      <div className="side-nav__connection">
        <StatusBadge variant="outline" className="status-badge--live">
          Live
        </StatusBadge>
        <small>UI preview only</small>
      </div>
      <div className="side-nav__sections">
        {sections.map((section, index) => (
          <SideNavSectionBlock
            key={section.label ?? section.items[0]?.to ?? index}
            section={section}
            headingId={`${baseId}-section-${index}`}
          />
        ))}
      </div>
      {footerLinks || meta || detail ? (
        <div className="side-nav__footer">
          {footerLinks ? <SideNavLinks items={footerLinks} /> : null}
          {meta ? <p className="side-nav__meta">{meta}</p> : null}
          {detail ? <p className="side-nav__detail">{detail}</p> : null}
        </div>
      ) : null}
    </nav>
  );
}

export default SideNav;
