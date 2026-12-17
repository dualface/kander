import { useEffect, useState } from "react";
import { ApiError, errorMessage, isAbort, type ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { HookDetailResponse, HookScope, ValidationIssue } from "../../typesM2";
import { Dialog } from "../Dialog";
import type { ToastMessage } from "../Toast";
import { HookTestPanel } from "./HookTestPanel";

interface HookEditorProps {
  api: ApiClient;
  selected: { scope: HookScope; name: string } | null;
  creatingScope: HookScope | null;
  serverAvailable: boolean;
  onSaved: (scope: HookScope, name: string) => void;
  onDeleted: () => void;
  onToast: (toast: ToastMessage) => void;
}

function defaultHookJson(scope: HookScope, name: string): string {
  if (scope === "server") {
    return JSON.stringify(
      {
        schema_version: 1,
        name: name || "notify",
        display_name: "Notify Hook",
        enabled: true,
        mode: "webhook",
        match: { events: ["task.moved"] },
        webhook: {
          url: "https://hooks.example.com/v1/notify",
          headers: { Authorization: "Bearer ${NOTIFY_TOKEN}" },
        },
      },
      null,
      2,
    );
  }
  return JSON.stringify(
    {
      schema_version: 1,
      name: name || "local-exec",
      display_name: "Local Exec Hook",
      enabled: true,
      mode: "exec",
      match: { events: ["task.moved"] },
      exec: {
        command: "./notify.sh",
        args: ["--task", "{{.TaskID}}"],
      },
    },
    null,
    2,
  );
}

export function HookEditor({ api, selected, creatingScope, serverAvailable, onSaved, onDeleted, onToast }: HookEditorProps) {
  const { t } = useI18n();
  const [detail, setDetail] = useState<HookDetailResponse | null>(null);
  const [newName, setNewName] = useState("");
  const [newScope, setNewScope] = useState<HookScope>("worker");
  const [rawJson, setRawJson] = useState("");
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [issues, setIssues] = useState<ValidationIssue[]>([]);
  const [confirmDelete, setConfirmDelete] = useState(false);

  const creating = creatingScope !== null;

  useEffect(() => {
    setError("");
    setIssues([]);
    setConfirmDelete(false);
    if (creatingScope !== null) {
      setDetail(null);
      setNewName("");
      setNewScope(creatingScope);
      setRawJson(defaultHookJson(creatingScope, ""));
      return;
    }
    if (!selected) {
      setDetail(null);
      setRawJson("");
      return;
    }
    const controller = new AbortController();
    setLoading(true);
    api
      .hook(selected.scope, selected.name, controller.signal)
      .then((data) => {
        setDetail(data);
        setRawJson(JSON.stringify(data.definition, null, 2));
        setLoading(false);
      })
      .catch((failure) => {
        if (!isAbort(failure)) {
          setError(errorMessage(failure));
          setLoading(false);
        }
      });
    return () => controller.abort();
  }, [api, selected, creatingScope]);

  if (!creating && !selected) {
    return (
      <section className="panel-card editor-empty">
        <p className="muted">{t("web.hooks_select_hint")}</p>
      </section>
    );
  }

  const activeScope: HookScope = creating ? newScope : (selected?.scope ?? "worker");
  const activeName = creating ? newName.trim() : (selected?.name ?? "");
  const scopeBlocked = activeScope === "server" && !serverAvailable;
  const hasRedacted = rawJson.includes("<redacted>");

  const save = async () => {
    setError("");
    setIssues([]);
    if (activeName === "") {
      setError(t("web.hooks_name_required"));
      return;
    }
    if (creating && hasRedacted) {
      setError(t("web.hooks_redacted_new_error"));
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
      const saved = await api.saveHook(activeScope, activeName, parsed);
      setDetail(saved.hook);
      setRawJson(JSON.stringify(saved.hook.definition, null, 2));
      onToast({ kind: "success", text: saved.created ? t("web.hooks_created", saved.name) : t("web.hooks_saved", saved.name) });
      onSaved(saved.scope, saved.name);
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
    if (!selected) {
      return;
    }
    setSaving(true);
    setError("");
    try {
      await api.deleteHook(selected.scope, selected.name);
      setConfirmDelete(false);
      onToast({ kind: "success", text: t("web.hooks_deleted", selected.name) });
      onDeleted();
    } catch (failure) {
      setError(errorMessage(failure));
    } finally {
      setSaving(false);
    }
  };

  const envRefs = detail?.env_references ? Object.entries(detail.env_references) : [];

  return (
    <section className="panel-card editor-pane" aria-label={creating ? t("web.hooks_new") : activeName}>
      <div className="panel-head">
        <div className="editor-title-group">
          <h2 className="panel-title">{creating ? t("web.hooks_new") : activeName}</h2>
          <span className="badge">{t(`web.hooks_scope_${activeScope}`)}</span>
          {detail && <span className="badge">{detail.mode}</span>}
        </div>
        <div className="page-actions">
          {!creating && (
            <button type="button" className="button" disabled={scopeBlocked || saving} onClick={() => setConfirmDelete(true)}>
              {t("web.delete")}
            </button>
          )}
          <button type="button" className="button button-primary" disabled={scopeBlocked || saving || loading} aria-busy={saving} onClick={() => void save()}>
            {saving ? t("actions.running") : t("web.save")}
          </button>
        </div>
      </div>

      {creating && (
        <div className="inline-fields">
          <label className="form-field">
            <span>{t("web.hooks_name_label")}</span>
            <input type="text" value={newName} placeholder="my-hook" onChange={(event) => setNewName(event.target.value)} />
          </label>
          <label className="form-field">
            <span>{t("web.hooks_scope_label")}</span>
            <select
              value={newScope}
              onChange={(event) => {
                const next = event.target.value as HookScope;
                setNewScope(next);
                setRawJson(defaultHookJson(next, newName));
              }}
            >
              <option value="worker">{t("web.hooks_scope_worker")}</option>
              <option value="server" disabled={!serverAvailable}>
                {t("web.hooks_scope_server")}
              </option>
            </select>
          </label>
        </div>
      )}

      {!creating && hasRedacted && (
        <div className="banner banner-info" role="status">
          {t("web.hooks_redacted_notice")}
        </div>
      )}

      {envRefs.length > 0 && (
        <div className="env-refs">
          <h3 className="subsection-title">{t("web.hooks_env_refs_title")}</h3>
          <dl className="kv">
            {envRefs.map(([fieldPath, vars]) => (
              <div key={fieldPath} className="kv-row">
                <dt>
                  <code>{fieldPath}</code>
                </dt>
                <dd>{vars.map((name) => `\${${name}}`).join(", ")}</dd>
              </div>
            ))}
          </dl>
        </div>
      )}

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
          <span>{t("web.hooks_json_label")}</span>
          <textarea
            className="code-editor"
            rows={14}
            value={rawJson}
            readOnly={scopeBlocked}
            spellCheck={false}
            onChange={(event) => setRawJson(event.target.value)}
          />
        </label>
      )}

      {!creating && selected && <HookTestPanel api={api} scope={selected.scope} name={selected.name} />}

      {confirmDelete && selected && (
        <Dialog
          title={t("web.hooks_delete_title")}
          submitLabel={t("web.delete")}
          busy={saving}
          onClose={() => setConfirmDelete(false)}
          onSubmit={() => void remove()}
        >
          <p>{t("web.hooks_delete_body", selected.name)}</p>
        </Dialog>
      )}
    </section>
  );
}
