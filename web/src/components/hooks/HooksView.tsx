import { useCallback, useEffect, useRef, useState } from "react";
import { errorMessage, isAbort, type ApiClient } from "../../api";
import { useLayoutTier } from "../../hooks/useLayoutTier";
import { useI18n } from "../../i18n";
import type { HookScope, HookScopeFilter, HooksListResponse } from "../../typesSettings";
import {
  AlertDialog,
  Banner,
  Button,
  EmptyState,
  GroupedList,
  Icon,
  ListRow,
  SegmentedControl,
  Spinner,
  type ToastMessage,
} from "../../ui";
import { HookDeliveriesPanel } from "./HookDeliveriesPanel";
import { HookEditor } from "./HookEditor";

interface HooksViewProps {
  api: ApiClient;
  discardTick?: number;
  onDirtyChange?: (dirty: boolean) => void;
  onToast: (toast: ToastMessage) => void;
}

type HooksTab = "hooks" | "deliveries";

type PendingHookAction =
  | { kind: "select"; scope: HookScope; name: string }
  | { kind: "create" }
  | { kind: "back" }
  | { kind: "scope"; scope: HookScopeFilter }
  | { kind: "tab"; tab: HooksTab };

export function HooksView({ api, discardTick = 0, onDirtyChange, onToast }: HooksViewProps) {
  const { t } = useI18n();
  const layoutTier = useLayoutTier();
  const isNarrow = layoutTier === "narrow";

  const [scopeFilter, setScopeFilter] = useState<HookScopeFilter>("all");
  const [tab, setTab] = useState<HooksTab>("hooks");
  const [data, setData] = useState<HooksListResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [reloading, setReloading] = useState(false);
  const [error, setError] = useState("");
  const [selected, setSelected] = useState<{ scope: HookScope; name: string } | null>(null);
  const [creatingScope, setCreatingScope] = useState<HookScope | null>(null);
  const creatingScopeRef = useRef<HookScope | null>(null);
  creatingScopeRef.current = creatingScope;
  const [mobileDetailOpen, setMobileDetailOpen] = useState(false);
  const [editorDirty, setEditorDirty] = useState(false);
  const [localDiscardTick, setLocalDiscardTick] = useState(0);
  const [pendingAction, setPendingAction] = useState<PendingHookAction | null>(null);

  const combinedDiscardTick = discardTick + localDiscardTick;
  const serverAvailable = data?.server_scope_available ?? false;

  const handleDirtyChange = useCallback(
    (dirty: boolean) => {
      setEditorDirty(dirty);
      onDirtyChange?.(dirty);
    },
    [onDirtyChange],
  );

  useEffect(() => {
    return () => {
      onDirtyChange?.(false);
    };
  }, [onDirtyChange]);

  const load = useCallback(
    async (signal?: AbortSignal) => {
      setLoading(true);
      setError("");
      try {
        const response = await api.hooks(scopeFilter, signal);
        setData(response);
        setSelected((current) => {
          if (creatingScopeRef.current !== null) {
            return current;
          }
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

  const runAction = useCallback(
    (action: PendingHookAction) => {
      if (action.kind === "select") {
        setCreatingScope(null);
        setSelected({ scope: action.scope, name: action.name });
        setMobileDetailOpen(true);
      } else if (action.kind === "create") {
        setTab("hooks");
        setSelected(null);
        setCreatingScope(scopeFilter === "server" && serverAvailable ? "server" : "worker");
        setMobileDetailOpen(true);
      } else if (action.kind === "back") {
        setCreatingScope(null);
        setMobileDetailOpen(false);
      } else if (action.kind === "scope") {
        setCreatingScope(null);
        setScopeFilter(action.scope);
      } else if (action.kind === "tab") {
        setCreatingScope(null);
        setTab(action.tab);
        if (action.tab === "deliveries") {
          setMobileDetailOpen(false);
        }
      }
    },
    [scopeFilter, serverAvailable],
  );

  const requestAction = useCallback(
    (action: PendingHookAction) => {
      if (
        action.kind === "select" &&
        creatingScope === null &&
        selected?.scope === action.scope &&
        selected?.name === action.name
      ) {
        if (isNarrow) {
          setMobileDetailOpen(true);
        }
        return;
      }
      if (action.kind === "scope" && action.scope === scopeFilter) {
        return;
      }
      if (action.kind === "tab" && action.tab === tab) {
        return;
      }
      if (editorDirty && tab === "hooks") {
        setPendingAction(action);
        return;
      }
      runAction(action);
    },
    [creatingScope, selected, isNarrow, scopeFilter, tab, editorDirty, runAction],
  );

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

  useEffect(() => {
    if (isNarrow && tab === "hooks" && (editorDirty || creatingScope !== null)) {
      setMobileDetailOpen(true);
    }
  }, [isNarrow, tab, editorDirty, creatingScope]);

  const narrowDetailVisible = mobileDetailOpen || editorDirty || creatingScope !== null;
  const inNarrowDetail = isNarrow && tab === "hooks" && narrowDetailVisible;
  const showList = !isNarrow || !narrowDetailVisible;
  const showDetail = !isNarrow || narrowDetailVisible;
  const hooks = data?.hooks ?? [];

  return (
    <div className="admin-page" aria-label={t("web.settings_sec_hooks")}>
      {!inNarrowDetail && (
        <>
          <div className="admin-page-head">
            <div className="admin-page-heading">
              <h2 className="admin-page-title">{t("web.hooks_title")}</h2>
              <p className="admin-page-subtitle">{t("web.hooks_subtitle")}</p>
            </div>
            <div className="admin-page-actions">
              <Button variant="secondary" size="sm" disabled={reloading} onClick={() => void triggerReload("worker")}>
                {t("web.hooks_reload_worker")}
              </Button>
              <Button variant="secondary" size="sm" disabled={!serverAvailable || reloading} onClick={() => void triggerReload("server")}>
                {t("web.hooks_reload_server")}
              </Button>
              <Button
                variant={tab === "deliveries" || isNarrow ? "primary" : "soft"}
                size="sm"
                icon="plus"
                onClick={() => requestAction({ kind: "create" })}
              >
                {t("web.hooks_new")}
              </Button>
            </div>
          </div>

          <div className="admin-toolbar">
            <SegmentedControl
              label={t("web.hooks_tabs_label")}
              value={tab}
              onChange={(next) => requestAction({ kind: "tab", tab: next })}
              options={[
                { value: "hooks", label: t("web.hooks_tab_list") },
                { value: "deliveries", label: t("web.hooks_tab_deliveries") },
              ]}
            />
            <div className="ui-segmented" role="group" aria-label={t("web.hooks_scope_label")}>
              {(["all", "worker", "server"] as const).map((item) => (
                <button
                  key={item}
                  type="button"
                  className={scopeFilter === item ? "ui-segment ui-segment-selected" : "ui-segment"}
                  aria-pressed={scopeFilter === item}
                  disabled={item === "server" && data !== null && !serverAvailable}
                  onClick={() => requestAction({ kind: "scope", scope: item })}
                >
                  {t(`web.hooks_scope_${item}`)}
                </button>
              ))}
            </div>
          </div>

          {data && !data.server_scope_available && (
            <Banner tone="info">{t("web.hooks_server_unavailable", data.server_scope.reason ?? "unavailable")}</Banner>
          )}

          {data &&
            data.hints.map((hint) => (
              <Banner key={hint.code} tone="warning">
                {hint.code === "worker_service_not_installed" ? t("web.hooks_worker_hint") : hint.message}
              </Banner>
            ))}
        </>
      )}

      {error !== "" && <Banner tone="error">{error}</Banner>}

      {tab === "deliveries" ? (
        <HookDeliveriesPanel api={api} scopeFilter={scopeFilter} serverAvailable={serverAvailable} onToast={onToast} />
      ) : loading && data === null ? (
        <div className="admin-surface admin-loading-state">
          <Spinner size="page" label={t("web.loading")} />
        </div>
      ) : (
        <div className={isNarrow ? "admin-detail-pane" : "admin-split"}>
          {showList && (
            <aside className="admin-list-pane" aria-label={t("web.hooks_list_label")}>
              {hooks.length === 0 ? (
                <div className="admin-surface">
                  <EmptyState icon="refresh" title={t("web.hooks_empty")} />
                </div>
              ) : (
                <GroupedList ariaLabel={t("web.hooks_list_label")}>
                  {hooks.map((hook) => {
                    const active = creatingScope === null && selected?.scope === hook.scope && selected?.name === hook.name;
                    return (
                      <ListRow
                        key={`${hook.scope}-${hook.name}`}
                        title={hook.display_name || hook.name}
                        subtitle={
                          <span className="admin-row-meta">
                            <span className="admin-pill admin-pill-muted">{t(`web.hooks_scope_${hook.scope}`)}</span>
                            <span className="admin-pill admin-pill-muted">{hook.mode}</span>
                            <span className={hook.enabled ? "admin-pill admin-pill-ok" : "admin-pill admin-pill-muted"}>
                              <Icon name={hook.enabled ? "check" : "circle-dashed"} size={12} />
                              <span>{hook.enabled ? t("web.opt_enabled") : t("web.opt_disabled")}</span>
                            </span>
                            {hook.counts.dead > 0 && (
                              <span className="admin-pill admin-pill-error">
                                <Icon name="error" size={12} />
                                <span>{t("web.hooks_dead_count", hook.counts.dead)}</span>
                              </span>
                            )}
                          </span>
                        }
                        selected={!isNarrow && active}
                        chevron={isNarrow}
                        onClick={() => requestAction({ kind: "select", scope: hook.scope, name: hook.name })}
                      />
                    );
                  })}
                </GroupedList>
              )}
            </aside>
          )}

          {showDetail && (
            <HookEditor
              api={api}
              selected={selected}
              creatingScope={creatingScope}
              serverAvailable={serverAvailable}
              discardTick={combinedDiscardTick}
              onBack={isNarrow ? () => requestAction({ kind: "back" }) : undefined}
              onDirtyChange={handleDirtyChange}
              onSaved={(scope, name) => {
                setCreatingScope(null);
                setSelected({ scope, name });
                void load();
              }}
              onDeleted={() => {
                setCreatingScope(null);
                setMobileDetailOpen(false);
                void load();
              }}
              onToast={onToast}
            />
          )}
        </div>
      )}

      {pendingAction !== null && (
        <AlertDialog
          title={t("web.admin_unsaved_title")}
          description={t("web.admin_unsaved_body")}
          confirmLabel={t("web.opt_unsaved_discard")}
          cancelLabel={t("web.opt_unsaved_keep")}
          danger
          onClose={() => setPendingAction(null)}
          onConfirm={() => {
            const next = pendingAction;
            setPendingAction(null);
            handleDirtyChange(false);
            setLocalDiscardTick((value) => value + 1);
            runAction(next);
          }}
        />
      )}
    </div>
  );
}
