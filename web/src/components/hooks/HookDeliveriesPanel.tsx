import { useCallback, useEffect, useState } from "react";
import { errorMessage, isAbort, type ApiClient } from "../../api";
import { formatTime } from "../../format";
import { useI18n } from "../../i18n";
import type { HookDelivery, HookScope, HookScopeFilter } from "../../typesM2";
import type { ToastMessage } from "../Toast";

interface HookDeliveriesPanelProps {
  api: ApiClient;
  scopeFilter: HookScopeFilter;
  serverAvailable: boolean;
  onToast: (toast: ToastMessage) => void;
}

const STATUSES = ["", "dead", "retry_wait", "pending", "running", "succeeded"] as const;

export function HookDeliveriesPanel({ api, scopeFilter, serverAvailable, onToast }: HookDeliveriesPanelProps) {
  const { t, language } = useI18n();
  const [status, setStatus] = useState<string>("");
  const [deliveries, setDeliveries] = useState<HookDelivery[]>([]);
  const [loading, setLoading] = useState(true);
  const [busyId, setBusyId] = useState<number | "all" | null>(null);
  const [error, setError] = useState("");

  const load = useCallback(
    async (signal?: AbortSignal) => {
      setLoading(true);
      setError("");
      try {
        const effectiveScope = scopeFilter === "server" && !serverAvailable ? "worker" : scopeFilter;
        const response = await api.hookDeliveries({ scope: effectiveScope, status: status || undefined, limit: 50 }, signal);
        setDeliveries(response.deliveries);
        setLoading(false);
      } catch (failure) {
        if (!isAbort(failure)) {
          setError(errorMessage(failure));
          setLoading(false);
        }
      }
    },
    [api, scopeFilter, serverAvailable, status],
  );

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  const retrySingle = async (item: HookDelivery) => {
    setBusyId(item.id);
    setError("");
    try {
      const result = await api.retryHooks({ scope: item.scope, delivery_id: item.id });
      onToast({ kind: "success", text: t("web.hooks_retried", result.requeued) });
      await load();
    } catch (failure) {
      setError(errorMessage(failure));
    } finally {
      setBusyId(null);
    }
  };

  const retryAllDlq = async (targetScope: HookScope) => {
    setBusyId("all");
    setError("");
    try {
      const result = await api.retryHooks({ scope: targetScope, all_dlq: true });
      onToast({ kind: "success", text: t("web.hooks_retried", result.requeued) });
      await load();
    } catch (failure) {
      setError(errorMessage(failure));
    } finally {
      setBusyId(null);
    }
  };

  return (
    <section className="panel-card" aria-label={t("web.hooks_tab_deliveries")}>
      <div className="panel-head">
        <label className="field">
          <span className="field-label">{t("web.hooks_status_filter")}</span>
          <select value={status} onChange={(event) => setStatus(event.target.value)}>
            {STATUSES.map((item) => (
              <option key={item || "all"} value={item}>
                {item === "" ? t("web.hooks_status_all") : item}
              </option>
            ))}
          </select>
        </label>
        <div className="page-actions">
          <button type="button" className="button" disabled={busyId !== null} onClick={() => void retryAllDlq("worker")}>
            {t("web.hooks_retry_dlq_worker")}
          </button>
          <button type="button" className="button" disabled={!serverAvailable || busyId !== null} onClick={() => void retryAllDlq("server")}>
            {t("web.hooks_retry_dlq_server")}
          </button>
        </div>
      </div>

      {error !== "" && (
        <div className="banner banner-error" role="alert">
          {error}
        </div>
      )}

      {loading && deliveries.length === 0 ? (
        <p className="muted">{t("web.loading")}</p>
      ) : deliveries.length === 0 ? (
        <p className="muted">{t("web.hooks_deliveries_empty")}</p>
      ) : (
        <div className="table-wrap">
          <table className="data-table">
            <thead>
              <tr>
                <th>{t("web.hooks_col_scope")}</th>
                <th>{t("web.hooks_col_hook")}</th>
                <th>{t("web.hooks_col_event")}</th>
                <th>{t("web.hooks_col_status")}</th>
                <th>{t("web.hooks_col_attempts")}</th>
                <th>{t("web.hooks_col_error")}</th>
                <th>{t("web.hooks_col_updated")}</th>
                <th>{t("web.hooks_col_action")}</th>
              </tr>
            </thead>
            <tbody>
              {deliveries.map((item) => (
                <tr key={`${item.scope}-${item.id}`}>
                  <td>
                    <span className="badge">{t(`web.hooks_scope_${item.scope}`)}</span>
                  </td>
                  <td>{item.hook_name}</td>
                  <td>
                    <code>{item.event_type}</code>
                  </td>
                  <td>
                    <span className={item.dead ? "badge badge-err" : item.status === "succeeded" ? "badge badge-ok" : "badge"}>{item.status}</span>
                  </td>
                  <td>{`${item.attempts}/${item.max_attempts}`}</td>
                  <td className="error-cell">{item.last_error || "—"}</td>
                  <td>{formatTime(item.updated_at, language)}</td>
                  <td>
                    <button
                      type="button"
                      className="button button-quiet"
                      disabled={(item.scope === "server" && !serverAvailable) || busyId !== null}
                      onClick={() => void retrySingle(item)}
                    >
                      {t("web.retry")}
                    </button>
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </section>
  );
}
