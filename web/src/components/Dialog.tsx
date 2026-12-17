import { useEffect, useId, useRef, type FormEvent, type KeyboardEvent, type ReactNode } from "react";
import { useI18n } from "../i18n";

const FOCUSABLE = 'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

function focusables(root: HTMLElement): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE));
}

interface DialogProps {
  title: string;
  onClose: () => void;
  onSubmit: () => void;
  submitLabel: string;
  submitDisabled?: boolean;
  busy?: boolean;
  error?: string;
  children: ReactNode;
}

export function Dialog({ title, onClose, onSubmit, submitLabel, submitDisabled = false, busy = false, error = "", children }: DialogProps) {
  const { t } = useI18n();
  const root = useRef<HTMLFormElement>(null);
  const titleId = useId();

  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    const form = root.current;
    if (form) {
      const target = form.querySelector<HTMLElement>("[data-autofocus]") ?? focusables(form)[0] ?? form;
      target.focus();
    }
    return () => previous?.focus?.();
  }, []);

  const onKeyDown = (event: KeyboardEvent<HTMLFormElement>) => {
    if (event.key === "Escape") {
      event.stopPropagation();
      if (!busy) {
        onClose();
      }
      return;
    }
    if (event.key !== "Tab" || !root.current) {
      return;
    }
    const items = focusables(root.current);
    if (items.length === 0) {
      event.preventDefault();
      return;
    }
    const first = items[0];
    const last = items[items.length - 1];
    const active = document.activeElement;
    if (event.shiftKey && (active === first || active === root.current)) {
      event.preventDefault();
      last.focus();
    } else if (!event.shiftKey && active === last) {
      event.preventDefault();
      first.focus();
    }
  };

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!busy && !submitDisabled) {
      onSubmit();
    }
  };

  return (
    <div
      className="dialog-backdrop"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget && !busy) {
          onClose();
        }
      }}
    >
      <form ref={root} className="dialog" role="dialog" aria-modal="true" aria-labelledby={titleId} tabIndex={-1} noValidate onKeyDown={onKeyDown} onSubmit={submit}>
        <h2 id={titleId} className="dialog-title">
          {title}
        </h2>
        <div className="dialog-body">{children}</div>
        {error !== "" && (
          <p className="dialog-error" role="alert">
            {error}
          </p>
        )}
        <div className="dialog-footer">
          <button type="button" className="button" onClick={onClose} disabled={busy}>
            {t("web.cancel")}
          </button>
          <button type="submit" className="button button-primary" disabled={busy || submitDisabled} aria-busy={busy}>
            {busy ? t("actions.running") : submitLabel}
          </button>
        </div>
      </form>
    </div>
  );
}
