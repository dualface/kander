import { useCallback, useEffect, useState } from "react";
import { errorMessage, isAbort, type ApiClient } from "../../api";
import { useLayoutTier } from "../../hooks/useLayoutTier";
import { useI18n } from "../../i18n";
import type { AgentSource, AgentsListResponse } from "../../typesSettings";
import { AlertDialog, Banner, Button, EmptyState, GroupedList, ListRow, Spinner, type ToastMessage } from "../../ui";
import { AgentEditor } from "./AgentEditor";

interface AgentsViewProps {
  api: ApiClient;
  discardTick?: number;
  onDirtyChange?: (dirty: boolean) => void;
  onToast: (toast: ToastMessage) => void;
}

type PendingItemAction =
  | { kind: "select"; name: string }
  | { kind: "create" }
  | { kind: "back" };

function sourcePillClass(source: AgentSource): string {
  switch (source) {
    case "global-overrides-embedded":
      return "admin-pill admin-pill-accent";
    case "global":
      return "admin-pill admin-pill-info";
    default:
      return "admin-pill admin-pill-muted";
  }
}

export function AgentsView({ api, discardTick = 0, onDirtyChange, onToast }: AgentsViewProps) {
  const { t } = useI18n();
  const layoutTier = useLayoutTier();
  const isNarrow = layoutTier === "narrow";

  const [data, setData] = useState<AgentsListResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [selected, setSelected] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);
  const [mobileDetailOpen, setMobileDetailOpen] = useState(false);
  const [editorDirty, setEditorDirty] = useState(false);
  const [localDiscardTick, setLocalDiscardTick] = useState(0);
  const [pendingAction, setPendingAction] = useState<PendingItemAction | null>(null);

  const combinedDiscardTick = discardTick + localDiscardTick;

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
        const response = await api.agents(signal);
        setData(response);
        setSelected((current) => {
          if (current && response.agents.some((agent) => agent.name === current)) {
            return current;
          }
          return response.agents[0]?.name ?? null;
        });
        setLoading(false);
      } catch (failure) {
        if (!isAbort(failure)) {
          setError(errorMessage(failure));
          setLoading(false);
        }
      }
    },
    [api],
  );

  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  const runItemAction = useCallback((action: PendingItemAction) => {
    if (action.kind === "select") {
      setCreating(false);
      setSelected(action.name);
      setMobileDetailOpen(true);
    } else if (action.kind === "create") {
      setCreating(true);
      setSelected(null);
      setMobileDetailOpen(true);
    } else {
      setCreating(false);
      setMobileDetailOpen(false);
    }
  }, []);

  const requestItemAction = useCallback(
    (action: PendingItemAction) => {
      if (action.kind === "select" && !creating && selected === action.name) {
        if (isNarrow) {
          setMobileDetailOpen(true);
        }
        return;
      }
      if (action.kind === "create" && creating) {
        if (isNarrow) {
          setMobileDetailOpen(true);
        }
        return;
      }
      if (editorDirty) {
        setPendingAction(action);
        return;
      }
      runItemAction(action);
    },
    [creating, selected, isNarrow, editorDirty, runItemAction],
  );

  useEffect(() => {
    if (isNarrow && (editorDirty || creating)) {
      setMobileDetailOpen(true);
    }
  }, [isNarrow, editorDirty, creating]);

  const narrowDetailVisible = mobileDetailOpen || editorDirty || creating;
  const showList = !isNarrow || !narrowDetailVisible;
  const showDetail = !isNarrow || narrowDetailVisible;
  const agents = data?.agents ?? [];

  return (
    <div className="admin-page" aria-label={t("web.settings_sec_agents")}>
      {showList && (
        <div className="admin-page-head">
          <div className="admin-page-heading">
            <h2 className="admin-page-title">{t("web.agents_title")}</h2>
            <p className="admin-page-subtitle">
              {data?.user_dir ? t("web.agents_subtitle_dir", data.user_dir) : t("web.agents_subtitle")}
            </p>
          </div>
          <div className="admin-page-actions">
            <Button
              variant={isNarrow ? "primary" : "soft"}
              size="sm"
              icon="plus"
              onClick={() => requestItemAction({ kind: "create" })}
            >
              {t("web.agents_new")}
            </Button>
          </div>
        </div>
      )}

      {error !== "" && <Banner tone="error">{error}</Banner>}

      {showList && data && data.invalid.length > 0 && (
        <Banner tone="warning">
          <strong>{t("web.agents_invalid_title")}</strong>
          <ul className="admin-issue-list">
            {data.invalid.map((item) => (
              <li key={item.path} className="admin-issue-item">
                <code>{item.name}</code>: {item.error}
              </li>
            ))}
          </ul>
        </Banner>
      )}

      {loading && data === null ? (
        <div className="admin-surface admin-loading-state">
          <Spinner size="page" label={t("web.loading")} />
        </div>
      ) : (
        <div className={isNarrow ? "admin-detail-pane" : "admin-split"}>
          {showList && (
            <aside className="admin-list-pane" aria-label={t("web.agents_list_label")}>
              {agents.length === 0 ? (
                <div className="admin-surface">
                  <EmptyState icon="settings" title={t("web.agents_empty")} />
                </div>
              ) : (
                <GroupedList ariaLabel={t("web.agents_list_label")}>
                  {agents.map((agent) => {
                    const active = !creating && selected === agent.name;
                    const primaryName = agent.display_name || agent.name;
                    const showSlug = agent.display_name !== undefined && agent.display_name !== "" && agent.display_name !== agent.name;
                    return (
                      <ListRow
                        key={agent.name}
                        title={primaryName}
                        subtitle={showSlug ? <span className="admin-mono">{agent.name}</span> : undefined}
                        trailing={
                          <span className={sourcePillClass(agent.source)}>
                            {t(`web.agents_src_${agent.source.replace(/-/g, "_")}`)}
                          </span>
                        }
                        selected={!isNarrow && active}
                        chevron={isNarrow}
                        onClick={() => requestItemAction({ kind: "select", name: agent.name })}
                      />
                    );
                  })}
                </GroupedList>
              )}
            </aside>
          )}

          {showDetail && (
            <AgentEditor
              api={api}
              selectedName={selected}
              creating={creating}
              discardTick={combinedDiscardTick}
              onBack={isNarrow ? () => requestItemAction({ kind: "back" }) : undefined}
              onDirtyChange={handleDirtyChange}
              onSaved={(name) => {
                setCreating(false);
                setSelected(name);
                void load();
              }}
              onDeleted={() => {
                setCreating(false);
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
            runItemAction(next);
          }}
        />
      )}
    </div>
  );
}
