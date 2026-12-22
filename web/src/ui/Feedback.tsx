import { useCallback, useEffect, useRef, type FocusEvent, type ReactNode } from "react";
import { useI18n } from "../i18n";
import { Icon, type IconName } from "./Icon";

export interface ToastAction {
  label: string;
  onClick: () => void;
}

export interface ToastMessage {
  kind: "success" | "error";
  text: string;
  action?: ToastAction;
}

export interface ToastProps {
  toast: ToastMessage | null;
  onDismiss: () => void;
  durationMs?: number;
}

export function Toast({ toast, onDismiss, durationMs = 5000 }: ToastProps) {
  const { t } = useI18n();
  const onDismissRef = useRef(onDismiss);
  onDismissRef.current = onDismiss;

  const toastElRef = useRef<HTMLDivElement>(null);
  const timerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const remainingRef = useRef(durationMs);
  const startedAtRef = useRef<number | null>(null);
  const hoveredRef = useRef(false);
  const focusedRef = useRef(false);

  const clearTimer = useCallback(() => {
    if (timerRef.current !== null) {
      clearTimeout(timerRef.current);
      timerRef.current = null;
    }
  }, []);

  const startTimer = useCallback(() => {
    clearTimer();
    if (hoveredRef.current || focusedRef.current) {
      return;
    }
    const delay = Math.max(0, remainingRef.current);
    startedAtRef.current = Date.now();
    timerRef.current = setTimeout(() => {
      timerRef.current = null;
      startedAtRef.current = null;
      remainingRef.current = 0;
      onDismissRef.current();
    }, delay);
  }, [clearTimer]);

  const pauseTimer = useCallback(() => {
    if (startedAtRef.current !== null) {
      const elapsed = Date.now() - startedAtRef.current;
      remainingRef.current = Math.max(0, remainingRef.current - elapsed);
      startedAtRef.current = null;
    }
    clearTimer();
  }, [clearTimer]);

  useEffect(() => {
    clearTimer();
    remainingRef.current = durationMs;
    startedAtRef.current = null;

    if (toast === null) {
      hoveredRef.current = false;
      focusedRef.current = false;
      return clearTimer;
    }

    if (toastElRef.current) {
      focusedRef.current = toastElRef.current.contains(document.activeElement);
    }

    if (toast.kind === "success") {
      startTimer();
    }
    return clearTimer;
  }, [toast, durationMs, clearTimer, startTimer]);

  if (toast === null) {
    return null;
  }

  const isError = toast.kind === "error";

  const onMouseEnter = () => {
    if (isError) {
      return;
    }
    hoveredRef.current = true;
    pauseTimer();
  };

  const onMouseLeave = () => {
    if (isError) {
      return;
    }
    hoveredRef.current = false;
    if (!focusedRef.current) {
      startTimer();
    }
  };

  const onFocus = () => {
    if (isError) {
      return;
    }
    focusedRef.current = true;
    pauseTimer();
  };

  const onBlur = (event: FocusEvent<HTMLDivElement>) => {
    if (isError) {
      return;
    }
    if (event.currentTarget.contains(event.relatedTarget as Node | null)) {
      return;
    }
    focusedRef.current = false;
    if (!hoveredRef.current) {
      startTimer();
    }
  };

  return (
    <div className="ui-toast-region">
      <div
        ref={toastElRef}
        className={`ui-toast ui-toast-${toast.kind}`}
        role={isError ? "alert" : "status"}
        onMouseEnter={onMouseEnter}
        onMouseLeave={onMouseLeave}
        onFocus={onFocus}
        onBlur={onBlur}
      >
        <Icon name={isError ? "error" : "check"} size={16} className="ui-toast-icon" />
        <span className="ui-toast-text">{toast.text}</span>
        {toast.action && (
          <button
            type="button"
            className="ui-toast-action"
            onClick={() => {
              toast.action?.onClick();
              onDismiss();
            }}
          >
            {toast.action.label}
          </button>
        )}
        <button type="button" className="ui-toast-dismiss" aria-label={t("web.dismiss")} onClick={onDismiss}>
          <Icon name="close" size={14} />
        </button>
      </div>
    </div>
  );
}

export type BannerTone = "info" | "warning" | "error" | "success";

export interface BannerProps {
  tone?: BannerTone;
  icon?: IconName;
  action?: ReactNode;
  className?: string;
  children: ReactNode;
}

const BANNER_ICONS: Record<BannerTone, IconName> = {
  info: "info",
  warning: "warning",
  error: "error",
  success: "check",
};

export function Banner({ tone = "info", icon, action, className, children }: BannerProps) {
  return (
    <div
      className={["ui-banner", `ui-banner-${tone}`, className ?? ""].filter(Boolean).join(" ")}
      role={tone === "error" ? "alert" : "status"}
    >
      <Icon name={icon ?? BANNER_ICONS[tone]} size={16} className="ui-banner-icon" />
      <div className="ui-banner-content">{children}</div>
      {action && <div className="ui-banner-action">{action}</div>}
    </div>
  );
}

export interface EmptyStateProps {
  icon?: IconName;
  title: string;
  description?: ReactNode;
  action?: ReactNode;
  className?: string;
}

export function EmptyState({ icon, title, description, action, className }: EmptyStateProps) {
  return (
    <div className={["ui-empty", className ?? ""].filter(Boolean).join(" ")}>
      {icon && (
        <span className="ui-empty-icon" aria-hidden="true">
          <Icon name={icon} size={28} />
        </span>
      )}
      <h3 className="ui-empty-title">{title}</h3>
      {description && <p className="ui-empty-desc">{description}</p>}
      {action && <div className="ui-empty-action">{action}</div>}
    </div>
  );
}

export type SpinnerSize = "row" | "button" | "page" | "panel";

const SPINNER_PIXELS: Record<SpinnerSize, number> = {
  row: 12,
  button: 18,
  page: 20,
  panel: 24,
};

export interface SpinnerProps {
  size?: SpinnerSize;
  label?: string;
  className?: string;
}

export function Spinner({ size = "page", label, className }: SpinnerProps) {
  const px = SPINNER_PIXELS[size];
  if (label) {
    return (
      <span className={["ui-spinner", className ?? ""].filter(Boolean).join(" ")} role="status">
        <Icon name="spinner" size={px} spin />
        <span className="ui-spinner-label">{label}</span>
      </span>
    );
  }
  return <Icon name="spinner" size={px} spin className={["ui-spinner-icon", className ?? ""].filter(Boolean).join(" ")} />;
}

export interface ProgressBarProps {
  value: number;
  max?: number;
  label: string;
  tone?: "accent" | "success" | "warning" | "danger";
  className?: string;
}

export function ProgressBar({ value, max = 100, label, tone = "accent", className }: ProgressBarProps) {
  const safeMax = max > 0 ? max : 100;
  const clamped = Math.max(0, Math.min(safeMax, value));
  const percent = (clamped / safeMax) * 100;

  return (
    <div
      className={["ui-progress", className ?? ""].filter(Boolean).join(" ")}
      role="progressbar"
      aria-label={label}
      aria-valuemin={0}
      aria-valuemax={safeMax}
      aria-valuenow={clamped}
    >
      <div className={`ui-progress-fill ui-progress-${tone}`} style={{ width: `${percent}%` }} />
    </div>
  );
}
