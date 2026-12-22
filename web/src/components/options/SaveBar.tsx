import { useEffect, useId, useRef, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { createPortal } from "react-dom";
import { useI18n } from "../../i18n";
import { Button } from "../../ui";
import { focusables, isComposingKey, isTopOverlay, popOverlay, pushOverlay, trapTabKey } from "../../ui/overlay";

export interface SaveBarProps {
  count: number;
  saving: boolean;
  disabled?: boolean;
  onSave: () => void;
  onDiscard: () => void;
}

export function SaveBar({ count, saving, disabled = false, onSave, onDiscard }: SaveBarProps) {
  const { t } = useI18n();
  if (count <= 0) {
    return null;
  }

  return (
    <div className="settings-savebar-wrap">
      <div className="settings-savebar">
        <span className="settings-savebar-count" role="status">
          {t("web.opt_unsaved_count", count)}
        </span>
        <div className="settings-savebar-actions">
          <Button variant="secondary" size="sm" disabled={saving} onClick={onDiscard}>
            {t("web.opt_discard")}
          </Button>
          <Button variant="primary" size="sm" disabled={disabled || saving} busy={saving} onClick={onSave}>
            {saving ? t("web.opt_saving") : t("web.opt_save")}
          </Button>
        </div>
      </div>
    </div>
  );
}

export interface UnsavedChangesDialogProps {
  busy?: boolean;
  onSave: () => void;
  onDiscard: () => void;
  onKeepEditing: () => void;
}

export function UnsavedChangesDialog({ busy = false, onSave, onDiscard, onKeepEditing }: UnsavedChangesDialogProps) {
  const { t } = useI18n();
  const rootRef = useRef<HTMLDivElement>(null);
  const overlayIdRef = useRef<symbol>(Symbol("unsaved-changes-dialog"));
  const busyRef = useRef(busy);
  const onKeepRef = useRef(onKeepEditing);
  const titleId = useId();
  const bodyId = useId();

  busyRef.current = busy;
  onKeepRef.current = onKeepEditing;

  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    const root = rootRef.current;
    if (root) {
      const target = focusables(root)[0] ?? root;
      target.focus();
    }
    return () => {
      previous?.focus?.();
    };
  }, []);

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
          onKeepRef.current();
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

  const onKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      if (!busy) {
        onKeepEditing();
      }
      return;
    }
    trapTabKey(event, rootRef.current);
  };

  return createPortal(
    <div
      className="ui-backdrop ui-alert-backdrop"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget && !busy) {
          onKeepEditing();
        }
      }}
    >
      <div
        ref={rootRef}
        className="ui-alert settings-unsaved-alert"
        role="alertdialog"
        aria-modal="true"
        aria-labelledby={titleId}
        aria-describedby={bodyId}
        tabIndex={-1}
        onKeyDown={onKeyDown}
      >
        <div className="ui-alert-content">
          <h2 id={titleId} className="ui-alert-title">
            {t("web.opt_unsaved_title")}
          </h2>
          <p id={bodyId} className="ui-alert-body">
            {t("web.opt_unsaved_body")}
          </p>
        </div>
        <div className="settings-alert-actions">
          <button
            type="button"
            className="ui-alert-btn ui-alert-btn-confirm"
            disabled={busy}
            aria-busy={busy || undefined}
            onClick={onSave}
          >
            {busy ? t("web.opt_saving") : t("web.opt_unsaved_save")}
          </button>
          <button type="button" className="ui-alert-btn ui-alert-btn-danger" disabled={busy} onClick={onDiscard}>
            {t("web.opt_unsaved_discard")}
          </button>
          <button type="button" className="ui-alert-btn" disabled={busy} onClick={onKeepEditing}>
            {t("web.opt_unsaved_keep")}
          </button>
        </div>
      </div>
    </div>,
    document.body,
  );
}
