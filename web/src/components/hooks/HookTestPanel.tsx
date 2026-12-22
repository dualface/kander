import { useId, useState } from "react";
import { errorMessage, type ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { HookScope, HookTestResponse } from "../../typesSettings";
import { Banner, Button, GroupedList, Icon, ListRow } from "../../ui";
import { parseJsonObject } from "../settings/JsonDefinition";

interface HookTestPanelProps {
  api: ApiClient;
  scope: HookScope;
  name: string;
}

const DEFAULT_EVENT = JSON.stringify(
  {
    type: "task.moved",
    project: "demo",
    task_id: "20261215-sample-task",
    state: "working",
    prev_state: "todo",
    actor: "agent",
    source: "hook-test",
  },
  null,
  2,
);

export function HookTestPanel({ api, scope, name }: HookTestPanelProps) {
  const { t } = useI18n();
  const fieldId = useId();
  const [eventText, setEventText] = useState(DEFAULT_EVENT);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<HookTestResponse | null>(null);

  const runDryTest = async () => {
    setError("");
    let parsedEvent: Record<string, unknown> | undefined;
    const trimmed = eventText.trim();
    if (trimmed !== "") {
      const parsed = parseJsonObject(trimmed, t);
      if (!parsed.ok) {
        setError(parsed.error);
        return;
      }
      parsedEvent = parsed.value;
    }
    setRunning(true);
    try {
      const response = await api.testHook(scope, name, parsedEvent);
      setResult(response);
    } catch (failure) {
      setError(errorMessage(failure));
    } finally {
      setRunning(false);
    }
  };

  return (
    <section className="admin-section" aria-label={t("web.hooks_test_title")}>
      <div className="admin-section-head">
        <h3 className="admin-section-title">{t("web.hooks_test_title")}</h3>
        <Button variant="secondary" size="sm" icon="play" disabled={running} busy={running} onClick={() => void runDryTest()}>
          {running ? t("actions.running") : t("web.hooks_test_run")}
        </Button>
      </div>

      <div className="admin-surface">
        <p className="admin-status-text">{t("web.hooks_dry_run_notice")}</p>

        <div className="ui-field">
          <label htmlFor={fieldId} className="ui-field-label">
            {t("web.hooks_test_event_label")}
          </label>
          <textarea
            id={fieldId}
            className="ui-input ui-textarea admin-code-editor admin-code-editor-sm"
            rows={8}
            value={eventText}
            spellCheck={false}
            onChange={(event) => setEventText(event.target.value)}
          />
        </div>

        {error !== "" && <Banner tone="error">{error}</Banner>}

        {result !== null && (
          <div className="admin-detail-pane" role="status">
            <div className="admin-status-line">
              <span className={result.matched ? "admin-pill admin-pill-ok" : "admin-pill admin-pill-attention"}>
                <Icon name={result.matched ? "check" : "warning"} size={14} />
                <span>{result.matched ? t("web.hooks_matched") : t("web.hooks_not_matched")}</span>
              </span>
              <span className="admin-pill admin-pill-muted">{t("web.hooks_dry_run_badge")}</span>
              {result.reason !== "" && <span className="admin-status-text">{result.reason}</span>}
            </div>

            {result.problems.length > 0 && (
              <ul className="admin-problem-list">
                {result.problems.map((problem, idx) => (
                  <li key={idx} className="admin-problem-item">
                    <Icon name="warning" size={14} />
                    <span>{problem}</span>
                  </li>
                ))}
              </ul>
            )}

            {result.webhook && (
              <div className="admin-preview-block">
                <h4 className="admin-preview-heading">{t("web.hooks_preview_webhook")}</h4>
                <GroupedList ariaLabel={t("web.hooks_preview_webhook")}>
                  <ListRow
                    className="admin-summary-row"
                    title={t("web.hooks_preview_method")}
                    trailing={<span className="admin-summary-value admin-mono">{result.webhook.method}</span>}
                  />
                  <ListRow
                    className="admin-summary-row"
                    title={t("web.hooks_preview_url")}
                    trailing={<span className="admin-summary-value admin-mono">{result.webhook.url}</span>}
                  />
                  <ListRow
                    className="admin-summary-row"
                    title={t("web.hooks_preview_signed")}
                    trailing={
                      <span className="admin-summary-value">
                        {result.webhook.signed ? t("web.opt_enabled") : t("web.opt_disabled")}
                      </span>
                    }
                  />
                </GroupedList>
                <pre className="admin-code-preview">{JSON.stringify(result.webhook.headers, null, 2)}</pre>
              </div>
            )}

            {result.exec && (
              <div className="admin-preview-block">
                <h4 className="admin-preview-heading">{t("web.hooks_preview_exec")}</h4>
                <GroupedList ariaLabel={t("web.hooks_preview_exec")}>
                  <ListRow
                    className="admin-summary-row"
                    title={t("web.hooks_preview_command")}
                    trailing={
                      <span className="admin-summary-value admin-mono">
                        {[result.exec.command, ...result.exec.args].join(" ")}
                      </span>
                    }
                  />
                  {result.exec.cwd && (
                    <ListRow
                      className="admin-summary-row"
                      title={t("web.hooks_preview_cwd")}
                      trailing={<span className="admin-summary-value admin-mono">{result.exec.cwd}</span>}
                    />
                  )}
                </GroupedList>
                <pre className="admin-code-preview">
                  {JSON.stringify({ custom_env: result.exec.custom_env ?? {}, injected_env: result.exec.injected_env ?? {} }, null, 2)}
                </pre>
              </div>
            )}
          </div>
        )}
      </div>
    </section>
  );
}
