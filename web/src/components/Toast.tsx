import { useI18n } from "../i18n";

export interface ToastMessage {
  kind: "success" | "error";
  text: string;
}

export function Toast({ toast, onDismiss }: { toast: ToastMessage | null; onDismiss: () => void }) {
  const { t } = useI18n();
  if (toast === null) {
    return null;
  }
  return (
    <div className={`toast toast-${toast.kind}`} role={toast.kind === "error" ? "alert" : "status"}>
      <span className="toast-text">{toast.text}</span>
      <button type="button" className="button button-quiet" onClick={onDismiss}>
        {t("web.dismiss")}
      </button>
    </div>
  );
}
