import {
  useEffect,
  useId,
  useRef,
  type FormEvent,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactNode,
} from "react";
import { createPortal } from "react-dom";
import { useI18n } from "../i18n";
import { Button, type ButtonVariant } from "./Button";
import { focusables, isComposingKey, isTopOverlay, popOverlay, pushOverlay, trapTabKey } from "./overlay";

export interface SheetProps {
  title: string;
  onClose: () => void;
  onSubmit?: () => void;
  submitLabel?: string;
  submitVariant?: ButtonVariant;
  submitDisabled?: boolean;
  cancelLabel?: string;
  busy?: boolean;
  error?: string;
  wide?: boolean;
  headerAction?: ReactNode;
  footer?: ReactNode;
  children: ReactNode;
}

export function Sheet({
  title,
  onClose,
  onSubmit,
  submitLabel,
  submitVariant = "primary",
  submitDisabled = false,
  cancelLabel,
  busy = false,
  error = "",
  wide = false,
  headerAction,
  footer,
  children,
}: SheetProps) {
  const { t } = useI18n();
  const rootRef = useRef<HTMLElement>(null);
  const overlayIdRef = useRef<symbol>(Symbol("sheet"));
  const busyRef = useRef(busy);
  const onCloseRef = useRef(onClose);
  const titleId = useId();

  busyRef.current = busy;
  onCloseRef.current = onClose;

  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    const root = rootRef.current;
    if (root) {
      const target = root.querySelector<HTMLElement>("[data-autofocus]") ?? focusables(root)[0] ?? root;
      target.focus();
    }
    return () => {
      previous?.focus?.();
    };
  }, []);

  useEffect(() => {
    if (!busy) {
      return;
    }
    const root = rootRef.current;
    if (!root) {
      return;
    }
    const active = document.activeElement as HTMLElement | null;
    if (!active || !root.contains(active) || active.matches(":disabled")) {
      const next = focusables(root)[0] ?? root;
      next.focus();
    }
  }, [busy]);

  useEffect(() => {
    const id = overlayIdRef.current;
    pushOverlay(id);

    const onWindowKeyDown = (event: KeyboardEvent) => {
      if (!isTopOverlay(id) || isComposingKey(event)) {
        return;
      }
      if (event.key === "Escape") {
        event.preventDefault();
        event.stopImmediatePropagation();
        if (!busyRef.current) {
          onCloseRef.current();
        }
        return;
      }
      if (event.key === "Tab") {
        trapTabKey(event, rootRef.current);
      }
    };

    window.addEventListener("keydown", onWindowKeyDown, true);
    return () => {
      popOverlay(id);
      window.removeEventListener("keydown", onWindowKeyDown, true);
    };
  }, []);

  const onKeyDown = (event: ReactKeyboardEvent<HTMLElement>) => {
    if (!isTopOverlay(overlayIdRef.current) || event.defaultPrevented) {
      return;
    }
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      if (!busy) {
        onClose();
      }
      return;
    }
    trapTabKey(event, rootRef.current);
  };

  const handleSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (onSubmit && !busy && !submitDisabled) {
      onSubmit();
    }
  };

  const sheetClass = ["ui-sheet", wide ? "ui-sheet-wide" : ""].filter(Boolean).join(" ");

  const inner = (
    <>
      <div className="ui-sheet-handle" aria-hidden="true" />
      <div className="ui-sheet-header">
        <h2 id={titleId} className="ui-sheet-title">
          {title}
        </h2>
        {headerAction && <div className="ui-sheet-header-action">{headerAction}</div>}
      </div>
      <div className="ui-sheet-body">{children}</div>
      {error !== "" && (
        <p className="ui-sheet-error" role="alert">
          {error}
        </p>
      )}
      {footer !== undefined ? (
        <div className="ui-sheet-footer">{footer}</div>
      ) : onSubmit && submitLabel ? (
        <div className="ui-sheet-footer">
          <Button variant="secondary" onClick={onClose} disabled={busy}>
            {cancelLabel ?? t("web.cancel")}
          </Button>
          <Button type="submit" variant={submitVariant} disabled={busy || submitDisabled} busy={busy}>
            {busy ? t("actions.running") : submitLabel}
          </Button>
        </div>
      ) : null}
    </>
  );

  return createPortal(
    <div
      className="ui-backdrop ui-sheet-backdrop"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget && !busy) {
          onClose();
        }
      }}
    >
      {onSubmit ? (
        <form
          ref={(el) => {
            rootRef.current = el;
          }}
          className={sheetClass}
          role="dialog"
          aria-modal="true"
          aria-labelledby={titleId}
          tabIndex={-1}
          noValidate
          onKeyDown={onKeyDown}
          onSubmit={handleSubmit}
        >
          {inner}
        </form>
      ) : (
        <div
          ref={(el) => {
            rootRef.current = el;
          }}
          className={sheetClass}
          role="dialog"
          aria-modal="true"
          aria-labelledby={titleId}
          tabIndex={-1}
          onKeyDown={onKeyDown}
        >
          {inner}
        </div>
      )}
    </div>,
    document.body,
  );
}

export interface AlertDialogProps {
  title: string;
  description?: ReactNode;
  confirmLabel: string;
  cancelLabel?: string;
  danger?: boolean;
  busy?: boolean;
  error?: string;
  onConfirm: () => void;
  onClose: () => void;
  children?: ReactNode;
}

export function AlertDialog({
  title,
  description,
  confirmLabel,
  cancelLabel,
  danger = false,
  busy = false,
  error = "",
  onConfirm,
  onClose,
  children,
}: AlertDialogProps) {
  const { t } = useI18n();
  const rootRef = useRef<HTMLFormElement>(null);
  const overlayIdRef = useRef<symbol>(Symbol("alert-dialog"));
  const busyRef = useRef(busy);
  const onCloseRef = useRef(onClose);
  const titleId = useId();
  const bodyId = useId();

  busyRef.current = busy;
  onCloseRef.current = onClose;

  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    const root = rootRef.current;
    if (root) {
      const target = root.querySelector<HTMLElement>("[data-autofocus]") ?? focusables(root)[0] ?? root;
      target.focus();
    }
    return () => {
      previous?.focus?.();
    };
  }, []);

  useEffect(() => {
    if (!busy) {
      return;
    }
    const root = rootRef.current;
    if (!root) {
      return;
    }
    const active = document.activeElement as HTMLElement | null;
    if (!active || !root.contains(active) || active.matches(":disabled")) {
      const next = focusables(root)[0] ?? root;
      next.focus();
    }
  }, [busy]);

  useEffect(() => {
    const id = overlayIdRef.current;
    pushOverlay(id);

    const onWindowKeyDown = (event: KeyboardEvent) => {
      if (!isTopOverlay(id) || isComposingKey(event)) {
        return;
      }
      if (event.key === "Escape") {
        event.preventDefault();
        event.stopImmediatePropagation();
        if (!busyRef.current) {
          onCloseRef.current();
        }
        return;
      }
      if (event.key === "Tab") {
        trapTabKey(event, rootRef.current);
      }
    };

    window.addEventListener("keydown", onWindowKeyDown, true);
    return () => {
      popOverlay(id);
      window.removeEventListener("keydown", onWindowKeyDown, true);
    };
  }, []);

  const onKeyDown = (event: ReactKeyboardEvent<HTMLFormElement>) => {
    if (!isTopOverlay(overlayIdRef.current) || event.defaultPrevented) {
      return;
    }
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      if (!busy) {
        onClose();
      }
      return;
    }
    trapTabKey(event, rootRef.current);
  };

  const handleSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (!busy) {
      onConfirm();
    }
  };

  const hasBody = Boolean(description || children);

  return createPortal(
    <div
      className="ui-backdrop ui-alert-backdrop"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget && !busy) {
          onClose();
        }
      }}
    >
      <form
        ref={rootRef}
        className="ui-alert"
        role="alertdialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={hasBody ? bodyId : undefined}
        tabIndex={-1}
        noValidate
        onKeyDown={onKeyDown}
        onSubmit={handleSubmit}
      >
        <div className="ui-alert-content">
          <h2 id={titleId} className="ui-alert-title">
            {title}
          </h2>
          {hasBody && (
            <div id={bodyId} className="ui-alert-body">
              {description}
              {children}
            </div>
          )}
          {error !== "" && (
            <p className="ui-sheet-error" role="alert">
              {error}
            </p>
          )}
        </div>
        <div className="ui-alert-actions">
          <button type="button" className="ui-alert-btn" disabled={busy} onClick={onClose}>
            {cancelLabel ?? t("web.cancel")}
          </button>
          <button
            type="submit"
            className={["ui-alert-btn", "ui-alert-btn-confirm", danger ? "ui-alert-btn-danger" : ""].filter(Boolean).join(" ")}
            disabled={busy}
            aria-busy={busy || undefined}
          >
            {busy ? t("actions.running") : confirmLabel}
          </button>
        </div>
      </form>
    </div>,
    document.body,
  );
}
