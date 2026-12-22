import { useCallback, useEffect, useState } from "react";
import { errorMessage, isAbort, type ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { HookScope, HookScopeFilter, HooksListResponse } from "../../typesM2";
import type { ToastMessage } from "../../ui";
import { HookDeliveriesPanel } from "./HookDeliveriesPanel";
import { HookEditor } from "./HookEditor";

interface HooksViewProps {
  api: ApiClient;
  onToast: (toast: ToastMessage) => void;
}

type HooksTab = "hooks" | "deliveries";

export function HooksView({ api, onToast }: HooksViewProps) {
  const { t } = useI18n();
  const [scopeFilter, setScopeFilter] = useState<HookScopeFilter>("all");
  const [tab, setTab] = useState<HooksTab>("hooks");
  const [data, setData] = useState<HooksListResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [reloading, setReloading] = useState(false);
  const [error, setError] = useState("");
  const [selected, setSelected] = useState<{ scope: HookScope; name: string } | null>(null);
  const [creatingScope, setCreatingScope] = useState<HookScope | null>(null);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      setLoading(true);
      setError("");
      try {
        const response = await api.hooks(scopeFilter, signal);
        setData(response);
        setSelected((current) => {
          if (current && response.hooks.some((item) => item.scope === current.scope && item.name === current.name)) {
            return current;
          }
          const first = response.hooks[0];
          return first ? { scope: first.scope, name: first.name } : null;
        });
        setLoading(false);
      } catch (failure) {
        if (!isAbort(failure)) {
          setError(errorMessage(failure));
          setLoading(false);
        }
      }
    },
    [api, scopeFilter],
  );

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  const serverAvailable = data?.server_scope_available ?? false;

  const triggerReload = async (targetScope: HookScope) => {
    setReloading(true);
    setError("");
    try {
      const result = await api.reloadHooks(targetScope);
      onToast({ kind: "success", text: t("web.hooks_reloaded", t(`web.hooks_scope_${result.scope}`), result.loaded, result.failed) });
      await load();
    } catch (failure) {
      setError(errorMessage(failure));
    } finally {
      setReloading(false);
    }
  };

  return (
    <div className="settings-embedded-page" aria-label={t("web.settings_sec_hooks")}>
      <div className="page-head">
        <div>
          <h2 className="page-title">{t("web.hooks_title")}</h2>
          <p className="muted">{t("web.hooks_subtitle")}</p>
        </div>
        <div className="page-actions">
          <div className="segmented" role="group" aria-label={t("web.hooks_scope_label")}>
            {(["all", "worker", "server"] as const).map((item) => (
              <button
                key={item}
                type="button"
                className={scopeFilter === item ? "segment segment-active" : "segment"}
                aria-pressed={scopeFilter === item}
                disabled={item === "server" && data !== null && !serverAvailable}
                onClick={() => setScopeFilter(item)}
              >
                {t(`web.hooks_scope_${item}`)}
              </button>
            ))}
          </div>
          <button type="button" className="button" disabled={reloading} onClick={() => void triggerReload("worker")}>
            {t("web.hooks_reload_worker")}
          </button>
          <button type="button" className="button" disabled={!serverAvailable || reloading} onClick={() => void triggerReload("server")}>
            {t("web.hooks_reload_server")}
          </button>
          <button
            type="button"
            className="button button-primary"
            onClick={() => {
              setTab("hooks");
              setSelected(null);
              setCreatingScope(scopeFilter === "server" && serverAvailable ? "server" : "worker");
            }}
          >
            {t("web.hooks_new")}
          </button>
        </div>
      </div>

      {data && !data.server_scope_available && (
        <div className="banner banner-info" role="status">
          {t("web.hooks_server_unavailable", data.server_scope.reason ?? "unavailable")}
        </div>
      )}

      {data &&
        data.hints.map((hint) => (
          <div key={hint.code} className="banner banner-warning" role="status">
            {hint.code === "worker_service_not_installed" ? t("web.hooks_worker_hint") : hint.message}
          </div>
        ))}

      {error !== "" && (
        <div className="banner banner-error" role="alert">
          {error}
        </div>
      )}

      <div className="segmented" role="tablist" aria-label={t("web.hooks_tabs_label")}>
        <button type="button" role="tab" aria-selected={tab === "hooks"} className={tab === "hooks" ? "segment segment-active" : "segment"} onClick={() => setTab("hooks")}>
          {t("web.hooks_tab_list")}
        </button>
        <button
          type="button"
          role="tab"
          aria-selected={tab === "deliveries"}
          className={tab === "deliveries" ? "segment segment-active" : "segment"}
          onClick={() => setTab("deliveries")}
        >
          {t("web.hooks_tab_deliveries")}
        </button>
      </div>

      {tab === "deliveries" ? (
        <HookDeliveriesPanel api={api} scopeFilter={scopeFilter} serverAvailable={serverAvailable} onToast={onToast} />
      ) : loading && data === null ? (
        <p className="muted state-box">{t("web.loading")}</p>
      ) : (
        <div className="split-layout">
          <aside className="panel-card list-pane" aria-label={t("web.hooks_list_label")}>
            {(data?.hooks ?? []).length === 0 ? (
              <p className="muted">{t("web.hooks_empty")}</p>
            ) : (
              <ul className="entity-list">
                {(data?.hooks ?? []).map((hook) => {
                  const active = creatingScope === null && selected?.scope === hook.scope && selected?.name === hook.name;
                  return (
                    <li key={`${hook.scope}-${hook.name}`}>
                      <button
                        type="button"
                        className={active ? "entity-item entity-item-active" : "entity-item"}
                        aria-current={active ? "true" : undefined}
                        onClick={() => {
                          setCreatingScope(null);
                          setSelected({ scope: hook.scope, name: hook.name });
                        }}
                      >
                        <div className="entity-item-head">
                          <strong>{hook.display_name || hook.name}</strong>
                          <span className="badge">{t(`web.hooks_scope_${hook.scope}`)}</span>
                        </div>
                        <div className="entity-item-meta">
                          <span className="badge">{hook.mode}</span>
                          {hook.counts.dead > 0 && <span className="badge badge-err">{t("web.hooks_dead_count", hook.counts.dead)}</span>}
                        </div>
                      </button>
                    </li>
                  );
                })}
              </ul>
            )}
          </aside>

          <HookEditor
            api={api}
            selected={selected}
            creatingScope={creatingScope}
            serverAvailable={serverAvailable}
            onSaved={(scope, name) => {
              setCreatingScope(null);
              setSelected({ scope, name });
              void load();
            }}
            onDeleted={() => {
              setCreatingScope(null);
              void load();
            }}
            onToast={onToast}
          />
        </div>
      )}
    </div>
  );
}
