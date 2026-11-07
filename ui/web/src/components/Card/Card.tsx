import { useId } from "react";
import { classNames } from "../../lib/classNames";
import "./Card.css";
import type { CardProps } from "./Card.types";

function Card({
  title,
  actions,
  size = "medium",
  className,
  children,
  ...props
}: CardProps) {
  const titleId = useId();
  const classes = classNames("card", `card--size-${size}`, className);
  const Element = title ? "section" : "div";

  return (
    <Element
      {...props}
      className={classes}
      aria-labelledby={title ? titleId : props["aria-labelledby"]}
    >
      {title || actions ? (
        <div className="card__header">
          {title ? (
            <h2 id={titleId} className="card__title">
              {title}
            </h2>
          ) : null}
          {actions}
        </div>
      ) : null}
      {children}
    </Element>
  );
}

export default Card;
