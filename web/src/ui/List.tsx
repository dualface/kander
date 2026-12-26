import { useId, useState, type ReactNode } from "react";
import { Icon, type IconName } from "./Icon";

export interface GroupedListProps {
  title?: string;
  footer?: string;
  ariaLabel?: string;
  className?: string;
  children: ReactNode;
}

export function GroupedList({ title, footer, ariaLabel, className, children }: GroupedListProps) {
  const headingId = useId();
  return (
    <section
      className={["ui-grouped-list", className ?? ""].filter(Boolean).join(" ")}
      aria-labelledby={title ? headingId : undefined}
      aria-label={!title ? ariaLabel : undefined}
    >
      {title && (
        <h3 id={headingId} className="ui-grouped-list-title">
          {title}
        </h3>
      )}
      <div className="ui-grouped-list-surface" role="list">
        {children}
      </div>
      {footer && <p className="ui-grouped-list-footer">{footer}</p>}
    </section>
  );
}

export interface ListRowProps {
  title: ReactNode;
  subtitle?: ReactNode;
  value?: ReactNode;
  icon?: IconName;
  leading?: ReactNode;
  trailing?: ReactNode;
  chevron?: boolean;
  danger?: boolean;
  selected?: boolean;
  disabled?: boolean;
  onClick?: () => void;
  className?: string;
}

export function ListRow({
  title,
  subtitle,
  value,
  icon,
  leading,
  trailing,
  chevron = false,
  danger = false,
  selected = false,
  disabled = false,
  onClick,
  className,
}: ListRowProps) {
  const hasLeading = Boolean(icon || leading);
  const classes = [
    "ui-list-row",
    hasLeading ? "ui-list-row-has-leading" : "",
    onClick ? "ui-list-row-clickable" : "",
    danger ? "ui-list-row-danger" : "",
    selected ? "ui-list-row-selected" : "",
    className ?? "",
  ]
    .filter(Boolean)
    .join(" ");

  const content = (
    <>
      {hasLeading && (
        <span className="ui-list-row-leading" aria-hidden="true">
          {leading ?? (icon && <Icon name={icon} size={16} />)}
        </span>
      )}
      <span className="ui-list-row-main">
        <span className="ui-list-row-title">{title}</span>
        {subtitle !== undefined && subtitle !== null && subtitle !== "" && (
          <span className="ui-list-row-subtitle">{subtitle}</span>
        )}
      </span>
      {value !== undefined && value !== null && value !== "" && (
        <span className="ui-list-row-value">{value}</span>
      )}
      {trailing}
      {chevron && <Icon name="chevron-right" size={16} className="ui-list-row-chevron" />}
    </>
  );

  if (onClick) {
    return (
      <div className="ui-list-row-item" role="listitem">
        <button
          type="button"
          className={classes}
          disabled={disabled}
          aria-current={selected ? "true" : undefined}
          onClick={onClick}
        >
          {content}
        </button>
      </div>
    );
  }

  return (
    <div className={["ui-list-row-item", classes].filter(Boolean).join(" ")} role="listitem">
      {content}
    </div>
  );
}

export interface DisclosureProps {
  title: ReactNode;
  meta?: ReactNode;
  defaultOpen?: boolean;
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  className?: string;
  children: ReactNode;
}

export function Disclosure({
  title,
  meta,
  defaultOpen = false,
  open: controlledOpen,
  onOpenChange,
  className,
  children,
}: DisclosureProps) {
  const [uncontrolledOpen, setUncontrolledOpen] = useState(defaultOpen);
  const panelId = useId();
  const isOpen = controlledOpen ?? uncontrolledOpen;

  const toggle = () => {
    const next = !isOpen;
    if (controlledOpen === undefined) {
      setUncontrolledOpen(next);
    }
    onOpenChange?.(next);
  };

  return (
    <div className={["ui-disclosure", isOpen ? "ui-disclosure-open" : "", className ?? ""].filter(Boolean).join(" ")}>
      <button
        type="button"
        className="ui-disclosure-trigger"
        aria-expanded={isOpen}
        aria-controls={panelId}
        onClick={toggle}
      >
        <Icon name={isOpen ? "chevron-down" : "chevron-right"} size={15} className="ui-disclosure-chevron" />
        <span className="ui-disclosure-title">{title}</span>
        {meta !== undefined && meta !== null && <span className="ui-disclosure-meta">{meta}</span>}
      </button>
      <div id={panelId} className="ui-disclosure-panel" hidden={!isOpen}>
        {children}
      </div>
    </div>
  );
}
