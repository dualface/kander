import { useCallback, useEffect, useState } from "react";
import { errorMessage, isAbort, type ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { AgentsListResponse } from "../../typesM2";
import type { ToastMessage } from "../../ui";
import { AgentEditor } from "./AgentEditor";

interface AgentsViewProps {
  api: ApiClient;
  onToast: (toast: ToastMessage) => void;
}

export function AgentsView({ api, onToast }: AgentsViewProps) {
  const { t } = useI18n();
  const [data, setData] = useState<AgentsListResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [selected, setSelected] = useState<string | null>(null);
  const [creating, setCreating] = useState(false);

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

  return (
    <div className="settings-embedded-page" aria-label={t("web.settings_sec_agents")}>
      <div className="page-head">
        <div>
          <h2 className="page-title">{t("web.agents_title")}</h2>
          <p className="muted">{data?.user_dir ? t("web.agents_subtitle_dir", data.user_dir) : t("web.agents_subtitle")}</p>
        </div>
        <div className="page-actions">
          <button
            type="button"
            className="button button-primary"
            onClick={() => {
              setCreating(true);
              setSelected(null);
            }}
          >
            {t("web.agents_new")}
          </button>
        </div>
      </div>

      {error !== "" && (
        <div className="banner banner-error" role="alert">
          {error}
        </div>
      )}

      {data && data.invalid.length > 0 && (
        <div className="banner banner-warning" role="status">
          <strong>{t("web.agents_invalid_title")}</strong>
          <ul className="issue-list">
            {data.invalid.map((item) => (
              <li key={item.path}>
                <code>{item.name}</code>: {item.error}
              </li>
            ))}
          </ul>
        </div>
      )}

      {loading && data === null ? (
        <p className="muted state-box">{t("web.loading")}</p>
      ) : (
        <div className="split-layout">
          <aside className="panel-card list-pane" aria-label={t("web.agents_list_label")}>
            <ul className="entity-list">
              {(data?.agents ?? []).map((agent) => {
                const active = !creating && selected === agent.name;
                return (
                  <li key={agent.name}>
                    <button
                      type="button"
                      className={active ? "entity-item entity-item-active" : "entity-item"}
                      aria-current={active ? "true" : undefined}
                      onClick={() => {
                        setCreating(false);
                        setSelected(agent.name);
                      }}
                    >
                      <div className="entity-item-head">
                        <strong>{agent.display_name || agent.name}</strong>
                        <span className={`badge agent-src-${agent.source}`}>{t(`web.agents_src_${agent.source.replace(/-/g, "_")}`)}</span>
                      </div>
                      <span className="muted mono-small">{agent.name}</span>
                    </button>
                  </li>
                );
              })}
            </ul>
          </aside>

          <AgentEditor
            api={api}
            selectedName={selected}
            creating={creating}
            onSaved={(name) => {
              setCreating(false);
              setSelected(name);
              void load();
            }}
            onDeleted={() => {
              setCreating(false);
              void load();
            }}
            onToast={onToast}
          />
        </div>
      )}
    </div>
  );
}
