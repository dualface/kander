import { useState } from "react";
import { errorMessage, type ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { HookScope, HookTestResponse } from "../../typesM2";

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
  const [eventText, setEventText] = useState(DEFAULT_EVENT);
  const [running, setRunning] = useState(false);
  const [error, setError] = useState("");
  const [result, setResult] = useState<HookTestResponse | null>(null);

  const runDryTest = async () => {
    setError("");
    let parsedEvent: Record<string, unknown> | undefined;
    const trimmed = eventText.trim();
    if (trimmed !== "") {
      try {
        const value = JSON.parse(trimmed);
        if (typeof value !== "object" || value === null || Array.isArray(value)) {
          setError(t("web.json_object_required"));
          return;
        }
        parsedEvent = value as Record<string, unknown>;
      } catch (failure) {
        setError(t("web.json_parse_error", errorMessage(failure)));
        return;
      }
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
    <section className="probe-box" aria-label={t("web.hooks_test_title")}>
      <div className="panel-head">
        <div>
          <h3 className="subsection-title">{t("web.hooks_test_title")}</h3>
          <p className="muted">{t("web.hooks_dry_run_notice")}</p>
        </div>
        <button type="button" className="button" disabled={running} aria-busy={running} onClick={() => void runDryTest()}>
          {running ? t("actions.running") : t("web.hooks_test_run")}
        </button>
      </div>

      <label className="form-field">
        <span>{t("web.hooks_test_event_label")}</span>
        <textarea className="code-editor" rows={8} value={eventText} spellCheck={false} onChange={(event) => setEventText(event.target.value)} />
      </label>

      {error !== "" && (
        <p className="inline-error" role="alert">
          {error}
        </p>
      )}

      {result !== null && (
        <div className="probe-result" role="status">
          <div className="entity-item-head">
            <span className="badge">{t("web.hooks_dry_run_badge")}</span>
            <span className={result.matched ? "badge badge-ok" : "badge badge-warn"}>
              {result.matched ? t("web.hooks_matched") : t("web.hooks_not_matched")}
            </span>
            {result.reason !== "" && <span className="muted">{result.reason}</span>}
          </div>

          {result.problems.length > 0 && (
            <ul className="warnings">
              {result.problems.map((problem, idx) => (
                <li key={idx}>{problem}</li>
              ))}
            </ul>
          )}

          {result.webhook && (
            <div className="dry-preview">
              <h4>{t("web.hooks_preview_webhook")}</h4>
              <dl className="kv">
                <div className="kv-row">
                  <dt>{t("web.hooks_preview_method")}</dt>
                  <dd>{result.webhook.method}</dd>
                </div>
                <div className="kv-row">
                  <dt>{t("web.hooks_preview_url")}</dt>
                  <dd>
                    <code>{result.webhook.url}</code>
                  </dd>
                </div>
                <div className="kv-row">
                  <dt>{t("web.hooks_preview_signed")}</dt>
                  <dd>{result.webhook.signed ? t("web.opt_enabled") : t("web.opt_disabled")}</dd>
                </div>
              </dl>
              <pre className="code-preview">{JSON.stringify(result.webhook.headers, null, 2)}</pre>
            </div>
          )}

          {result.exec && (
            <div className="dry-preview">
              <h4>{t("web.hooks_preview_exec")}</h4>
              <dl className="kv">
                <div className="kv-row">
                  <dt>{t("web.hooks_preview_command")}</dt>
                  <dd>
                    <code>{[result.exec.command, ...result.exec.args].join(" ")}</code>
                  </dd>
                </div>
                {result.exec.cwd && (
                  <div className="kv-row">
                    <dt>{t("web.hooks_preview_cwd")}</dt>
                    <dd>
                      <code>{result.exec.cwd}</code>
                    </dd>
                  </div>
                )}
              </dl>
              <pre className="code-preview">
                {JSON.stringify({ custom_env: result.exec.custom_env ?? {}, injected_env: result.exec.injected_env ?? {} }, null, 2)}
              </pre>
            </div>
          )}
        </div>
      )}
    </section>
  );
}
