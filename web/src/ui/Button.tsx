import { forwardRef, type ButtonHTMLAttributes, type ReactNode } from "react";
import { Icon, type IconName } from "./Icon";

export type ButtonVariant = "primary" | "secondary" | "soft" | "danger" | "text";
export type ButtonSize = "md" | "sm";

export interface ButtonProps extends Omit<ButtonHTMLAttributes<HTMLButtonElement>, "children"> {
  variant?: ButtonVariant;
  size?: ButtonSize;
  busy?: boolean;
  icon?: IconName;
  trailingIcon?: IconName;
  fullWidth?: boolean;
  children?: ReactNode;
}

export const Button = forwardRef<HTMLButtonElement, ButtonProps>(function Button(
  {
    variant = "secondary",
    size = "md",
    busy = false,
    icon,
    trailingIcon,
    fullWidth = false,
    disabled,
    type = "button",
    className,
    children,
    ...rest
  },
  ref,
) {
  const classes = [
    "ui-btn",
    `ui-btn-${variant}`,
    size === "sm" ? "ui-btn-sm" : "ui-btn-md",
    fullWidth ? "ui-btn-full" : "",
    busy ? "ui-btn-busy" : "",
    className ?? "",
  ]
    .filter(Boolean)
    .join(" ");

  return (
    <button
      ref={ref}
      type={type}
      className={classes}
      disabled={disabled || busy}
      aria-busy={busy || undefined}
      {...rest}
    >
      {busy ? (
        <Icon name="spinner" size={size === "sm" ? 15 : 18} className="ui-btn-icon" />
      ) : (
        icon && <Icon name={icon} size={size === "sm" ? 15 : 18} className="ui-btn-icon" />
      )}
      {children !== undefined && children !== null && <span className="ui-btn-label">{children}</span>}
      {!busy && trailingIcon && <Icon name={trailingIcon} size={size === "sm" ? 15 : 18} className="ui-btn-icon" />}
    </button>
  );
});

export type IconButtonVariant = "default" | "floating" | "primary" | "ghost";

export interface IconButtonProps extends Omit<ButtonHTMLAttributes<HTMLButtonElement>, "children"> {
  icon: IconName;
  label: string;
  variant?: IconButtonVariant;
  size?: "md" | "sm";
  pressed?: boolean;
  busy?: boolean;
}

export const IconButton = forwardRef<HTMLButtonElement, IconButtonProps>(function IconButton(
  {
    icon,
    label,
    variant = "default",
    size = "md",
    pressed = false,
    busy = false,
    disabled,
    type = "button",
    className,
    ...rest
  },
  ref,
) {
  const classes = [
    "ui-icon-btn",
    `ui-icon-btn-${variant}`,
    size === "sm" ? "ui-icon-btn-sm" : "ui-icon-btn-md",
    pressed ? "ui-icon-btn-pressed" : "",
    className ?? "",
  ]
    .filter(Boolean)
    .join(" ");

  return (
    <button
      ref={ref}
      type={type}
      className={classes}
      aria-label={label}
      disabled={disabled || busy}
      aria-busy={busy || undefined}
      {...rest}
    >
      <Icon name={busy ? "spinner" : icon} size={size === "sm" ? 16 : 20} />
    </button>
  );
});
