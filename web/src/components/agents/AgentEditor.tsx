import { useEffect, useState } from "react";
import { ApiError, errorMessage, isAbort, type ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { AgentCheckResponse, AgentDetailResponse, ValidationIssue } from "../../typesM2";
import { Dialog } from "../Dialog";
import type { ToastMessage } from "../Toast";

interface AgentEditorProps {
  api: ApiClient;
  selectedName: string | null;
  creating: boolean;
  onSaved: (name: string) => void;
  onDeleted: () => void;
  onToast: (toast: ToastMessage) => void;
}

const NEW_AGENT_TEMPLATE = (name: string) =>
  JSON.stringify(
    {
      schema_version: 2,
      name: name || "my-agent",
      display_name: "My Agent",
      path: "my-agent",
      args: {
        start: ["--run", "{prompt}"],
        resume: ["--resume", "{session}"],
      },
      session: {
        mode: "generated",
      },
    },
    null,
    2,
  );

export function AgentEditor({ api, selectedName, creating, onSaved, onDeleted, onToast }: AgentEditorProps) {
  const { t } = useI18n();
  const [detail, setDetail] = useState<AgentDetailResponse | null>(null);
  const [viewBuiltin, setViewBuiltin] = useState(false);
  const [newName, setNewName] = useState("");
  const [rawJson, setRawJson] = useState("");
  const [editingOverride, setEditingOverride] = useState(false);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [issues, setIssues] = useState<ValidationIssue[]>([]);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [probeDiscovery, setProbeDiscovery] = useState(false);
  const [checking, setChecking] = useState(false);
  const [checkResult, setCheckResult] = useState<AgentCheckResponse | null>(null);

  useEffect(() => {
    setError("");
    setIssues([]);
    setCheckResult(null);
    setConfirmDelete(false);
    setEditingOverride(false);
    if (creating) {
      setDetail(null);
      setViewBuiltin(false);
      setNewName("");
      setRawJson(NEW_AGENT_TEMPLATE("my-agent"));
      return;
    }
    if (!selectedName) {
      setDetail(null);
      setRawJson("");
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    api
      .agent(selectedName, viewBuiltin, controller.signal)
      .then((data) => {
        setDetail(data);
        setRawJson(data.raw || JSON.stringify(data.definition, null, 2));
        setLoading(false);
      })
      .catch((failure) => {
        if (!isAbort(failure)) {
          setError(errorMessage(failure));
          setLoading(false);
        }
      });
    return () => controller.abort();
  }, [api, selectedName, creating, viewBuiltin]);

  useEffect(() => {
    setViewBuiltin(false);
  }, [selectedName]);

  if (!creating && !selectedName) {
    return (
      <section className="panel-card editor-empty">
        <p className="muted">{t("web.agents_select_hint")}</p>
      </section>
    );
  }

  const isPureBuiltin = !creating && detail !== null && detail.source === "embedded" && !detail.overridden;
  const isReadOnly = !creating && (viewBuiltin || (isPureBuiltin && !editingOverride));
  const targetName = creating ? newName.trim() : (selectedName ?? "");

  const save = async () => {
    setError("");
    setIssues([]);
    if (targetName === "") {
      setError(t("web.agents_name_required"));
      return;
    }
    let parsed: Record<string, unknown>;
    try {
      const value = JSON.parse(rawJson);
      if (typeof value !== "object" || value === null || Array.isArray(value)) {
        setError(t("web.json_object_required"));
        return;
      }
      parsed = value as Record<string, unknown>;
    } catch (failure) {
      setError(t("web.json_parse_error", errorMessage(failure)));
      return;
    }
    setSaving(true);
    try {
      const saved = await api.saveAgent(targetName, parsed);
      setDetail(saved);
      setRawJson(saved.raw || JSON.stringify(saved.definition, null, 2));
      setEditingOverride(false);
      setViewBuiltin(false);
      onToast({ kind: "success", text: saved.created ? t("web.agents_created", saved.name) : t("web.agents_saved", saved.name) });
      onSaved(saved.name);
    } catch (failure) {
      if (failure instanceof ApiError) {
        setError(failure.message);
        setIssues(failure.details);
      } else {
        setError(errorMessage(failure));
      }
    } finally {
      setSaving(false);
    }
  };

  const remove = async () => {
    if (!selectedName) {
      return;
    }
    setSaving(true);
    setError("");
    try {
      const result = await api.deleteAgent(selectedName);
      setConfirmDelete(false);
      onToast({
        kind: "success",
        text: result.restored_builtin ? t("web.agents_restored", result.name) : t("web.agents_deleted", result.name),
      });
      onDeleted();
    } catch (failure) {
      setError(errorMessage(failure));
    } finally {
      setSaving(false);
    }
  };

  const runCheck = async () => {
    if (!selectedName) {
      return;
    }
    setChecking(true);
    setError("");
    try {
      const result = await api.checkAgent(selectedName, probeDiscovery);
      setCheckResult(result);
    } catch (failure) {
      setError(errorMessage(failure));
    } finally {
      setChecking(false);
    }
  };

  return (
    <section className="panel-card editor-pane" aria-label={creating ? t("web.agents_new") : targetName}>
      <div className="panel-head">
        <div className="editor-title-group">
          <h2 className="panel-title">{creating ? t("web.agents_new") : targetName}</h2>
          {detail && <span className={`badge agent-src-${detail.source}`}>{t(`web.agents_src_${detail.source.replace(/-/g, "_")}`)}</span>}
        </div>
        <div className="page-actions">
          {!creating && detail?.overridden && (
            <button type="button" className="button" onClick={() => setViewBuiltin((value) => !value)}>
              {viewBuiltin ? t("web.agents_view_override") : t("web.agents_view_builtin")}
            </button>
          )}
          {!creating && isPureBuiltin && !editingOverride && (
            <button type="button" className="button" onClick={() => setEditingOverride(true)}>
              {t("web.agents_customize")}
            </button>
          )}
          {!creating && (
            <button
              type="button"
              className="button"
              disabled={isPureBuiltin || saving}
              title={isPureBuiltin ? t("web.agents_builtin_readonly") : undefined}
              onClick={() => setConfirmDelete(true)}
            >
              {detail?.overridden ? t("web.agents_restore_builtin") : t("web.delete")}
            </button>
          )}
          {!isReadOnly && (
            <button type="button" className="button button-primary" disabled={saving || loading} aria-busy={saving} onClick={() => void save()}>
              {saving ? t("actions.running") : t("web.save")}
            </button>
          )}
        </div>
      </div>

      {creating && (
        <label className="form-field">
          <span>{t("web.agents_name_label")}</span>
          <input
            type="text"
            value={newName}
            placeholder="my-agent"
            onChange={(event) => setNewName(event.target.value)}
          />
        </label>
      )}

      {detail && <p className="muted mono-path">{detail.path}</p>}

      {error !== "" && (
        <div className="banner banner-error" role="alert">
          <p>{error}</p>
          {issues.length > 0 && (
            <ul className="issue-list">
              {issues.map((issue, idx) => (
                <li key={`${issue.field ?? "err"}-${idx}`}>
                  {issue.field ? <code>{issue.field}</code> : null}
                  {issue.field ? ": " : ""}
                  {issue.message}
                  {issue.detail ? ` (${issue.detail})` : ""}
                </li>
              ))}
            </ul>
          )}
        </div>
      )}

      {loading ? (
        <p className="muted">{t("web.loading")}</p>
      ) : (
        <label className="form-field">
          <span>{t("web.agents_json_label")}</span>
          <textarea
            className="code-editor"
            rows={16}
            value={rawJson}
            readOnly={isReadOnly}
            spellCheck={false}
            onChange={(event) => setRawJson(event.target.value)}
          />
        </label>
      )}

      {!creating && selectedName && (
        <div className="probe-box">
          <div className="panel-head">
            <h3 className="subsection-title">{t("web.agents_check_title")}</h3>
            <div className="page-actions">
              <label className="toggle">
                <input type="checkbox" checked={probeDiscovery} onChange={(event) => setProbeDiscovery(event.target.checked)} />
                <span>{t("web.agents_probe_discovery")}</span>
              </label>
              <button type="button" className="button" disabled={checking} aria-busy={checking} onClick={() => void runCheck()}>
                {checking ? t("actions.running") : t("web.agents_check_button")}
              </button>
            </div>
          </div>

          {checkResult !== null && (
            <div className="probe-result" role="status">
              <p className={checkResult.passed ? "probe-pass" : "probe-fail"}>
                {checkResult.passed ? t("web.agents_check_passed", checkResult.agent) : t("web.agents_check_failed", checkResult.agent)}
                {checkResult.error ? `: ${checkResult.error}` : ""}
              </p>
              <ul className="probe-steps">
                {checkResult.steps.map((step) => (
                  <li key={step.name} className={`probe-step probe-step-${step.status}`}>
                    <span className="badge">{step.status.toUpperCase()}</span>
                    <strong>{step.name}</strong>
                    <span>{step.detail}</span>
                  </li>
                ))}
              </ul>
              {checkResult.preview && (
                <pre className="code-preview">{JSON.stringify(checkResult.preview, null, 2)}</pre>
              )}
            </div>
          )}
        </div>
      )}

      {confirmDelete && selectedName && (
        <Dialog
          title={detail?.overridden ? t("web.agents_restore_builtin") : t("web.agents_delete_title")}
          submitLabel={detail?.overridden ? t("web.agents_restore_builtin") : t("web.delete")}
          busy={saving}
          onClose={() => setConfirmDelete(false)}
          onSubmit={() => void remove()}
        >
          <p>{detail?.overridden ? t("web.agents_restore_body", selectedName) : t("web.agents_delete_body", selectedName)}</p>
        </Dialog>
      )}
    </section>
  );
}
