import { useCallback, useEffect, useState } from "react";
import { errorMessage, isAbort, type ApiClient } from "../../api";
import { formatTime } from "../../format";
import { useI18n } from "../../i18n";
import type { HookDelivery, HookScope, HookScopeFilter } from "../../typesSettings";
import {
  Banner,
  Button,
  EmptyState,
  GroupedList,
  Icon,
  ListRow,
  SelectMenu,
  Spinner,
  type IconName,
  type ToastMessage,
} from "../../ui";

interface HookDeliveriesPanelProps {
  api: ApiClient;
  scopeFilter: HookScopeFilter;
  serverAvailable: boolean;
  onToast: (toast: ToastMessage) => void;
}

const STATUSES = ["", "dead", "retry_wait", "pending", "running", "succeeded"] as const;

function deliveryStatusMeta(status: string, dead: boolean): { icon: IconName; pillClass: string; key: string | null } {
  if (dead || status === "dead") {
    return { icon: "error", pillClass: "admin-pill admin-pill-error", key: "web.hooks_delivery_status_dead" };
  }
  switch (status) {
    case "retry_wait":
      return { icon: "clock", pillClass: "admin-pill admin-pill-attention", key: "web.hooks_delivery_status_retry_wait" };
    case "pending":
      return { icon: "circle-dashed", pillClass: "admin-pill admin-pill-muted", key: "web.hooks_delivery_status_pending" };
    case "running":
      return { icon: "spinner", pillClass: "admin-pill admin-pill-info", key: "web.hooks_delivery_status_running" };
    case "succeeded":
      return { icon: "check", pillClass: "admin-pill admin-pill-ok", key: "web.hooks_delivery_status_succeeded" };
    default:
      return { icon: "info", pillClass: "admin-pill admin-pill-muted", key: null };
  }
}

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

  const statusOptions = STATUSES.map((item) => ({
    value: item,
    label: item === "" ? t("web.hooks_status_all") : t(`web.hooks_delivery_status_${item}`),
  }));

  return (
    <section className="admin-section" aria-label={t("web.hooks_tab_deliveries")}>
      <div className="admin-toolbar">
        <div className="admin-delivery-filter">
          <SelectMenu
            ariaLabel={t("web.hooks_status_filter")}
            value={status}
            onChange={setStatus}
            options={statusOptions}
          />
        </div>
        <div className="admin-page-actions">
          <Button variant="secondary" size="sm" disabled={busyId !== null} onClick={() => void retryAllDlq("worker")}>
            {t("web.hooks_retry_dlq_worker")}
          </Button>
          <Button variant="secondary" size="sm" disabled={!serverAvailable || busyId !== null} onClick={() => void retryAllDlq("server")}>
            {t("web.hooks_retry_dlq_server")}
          </Button>
        </div>
      </div>

      {error !== "" && <Banner tone="error">{error}</Banner>}

      {loading && deliveries.length === 0 ? (
        <div className="admin-surface admin-loading-state">
          <Spinner size="page" label={t("web.loading")} />
        </div>
      ) : deliveries.length === 0 ? (
        <div className="admin-surface">
          <EmptyState icon="refresh" title={t("web.hooks_deliveries_empty")} />
        </div>
      ) : (
        <GroupedList ariaLabel={t("web.hooks_tab_deliveries")}>
          {deliveries.map((item) => {
            const meta = deliveryStatusMeta(item.status, item.dead);
            return (
              <ListRow
                key={`${item.scope}-${item.id}`}
                className="admin-delivery-row"
                title={
                  <span className="admin-delivery-head">
                    <span>{item.hook_name}</span>
                    <span className="admin-pill admin-pill-muted">{t(`web.hooks_scope_${item.scope}`)}</span>
                    <code className="admin-pill admin-mono">{item.event_type}</code>
                  </span>
                }
                subtitle={
                  <span className="admin-delivery-sub">
                    <span className="admin-delivery-meta">
                      <span className={meta.pillClass}>
                        <Icon name={meta.icon} size={13} />
                        <span>{meta.key ? t(meta.key) : item.status}</span>
                      </span>
                      <span>{t("web.hooks_attempts_value", item.attempts, item.max_attempts)}</span>
                      <span>{formatTime(item.updated_at, language)}</span>
                    </span>
                    {item.last_error !== "" && <span className="admin-delivery-error">{item.last_error}</span>}
                  </span>
                }
                trailing={
                  <Button
                    variant="secondary"
                    size="sm"
                    disabled={(item.scope === "server" && !serverAvailable) || busyId !== null}
                    busy={busyId === item.id}
                    onClick={() => void retrySingle(item)}
                  >
                    {t("web.retry")}
                  </Button>
                }
              />
            );
          })}
        </GroupedList>
      )}
    </section>
  );
}
