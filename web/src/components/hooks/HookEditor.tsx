import { useEffect, useState } from "react";
import { ApiError, errorMessage, isAbort, type ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { HookDetailResponse, HookScope, ValidationIssue } from "../../typesSettings";
import {
  AlertDialog,
  Banner,
  Button,
  EmptyState,
  GroupedList,
  Icon,
  ListRow,
  SelectMenu,
  TextField,
  type ToastMessage,
} from "../../ui";
import {
  JsonDefinition,
  parseJsonObject,
  readBoolean,
  readRecord,
  readString,
  readStringArray,
} from "../settings/JsonDefinition";
import { HookTestPanel } from "./HookTestPanel";

interface HookEditorProps {
  api: ApiClient;
  selected: { scope: HookScope; name: string } | null;
  creatingScope: HookScope | null;
  serverAvailable: boolean;
  discardTick?: number;
  onBack?: () => void;
  onDirtyChange?: (dirty: boolean) => void;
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
        command: ["./notify.sh", "--task", "{{.TaskID}}"],
      },
    },
    null,
    2,
  );
}

export function HookEditor({
  api,
  selected,
  creatingScope,
  serverAvailable,
  discardTick = 0,
  onBack,
  onDirtyChange,
  onSaved,
  onDeleted,
  onToast,
}: HookEditorProps) {
  const { t } = useI18n();
  const [detail, setDetail] = useState<HookDetailResponse | null>(null);
  const [loadedKey, setLoadedKey] = useState<string | null>(null);
  const [newName, setNewName] = useState("");
  const [newScope, setNewScope] = useState<HookScope>("worker");
  const [rawJson, setRawJson] = useState("");
  const [savedJson, setSavedJson] = useState("");
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [issues, setIssues] = useState<ValidationIssue[]>([]);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [pendingNewScope, setPendingNewScope] = useState<HookScope | null>(null);

  const creating = creatingScope !== null;
  const activeSelectedScope = creating ? null : (selected?.scope ?? null);
  const activeSelectedName = creating ? null : (selected?.name ?? null);
  const requestKey =
    activeSelectedScope !== null && activeSelectedName !== null
      ? `${activeSelectedScope}:${activeSelectedName}:${discardTick}`
      : null;

  useEffect(() => {
    setError("");
    setIssues([]);
    setConfirmDelete(false);
    setPendingNewScope(null);
    if (creatingScope !== null) {
      const template = defaultHookJson(creatingScope, "");
      setDetail(null);
      setLoadedKey(null);
      setNewName("");
      setNewScope(creatingScope);
      setRawJson(template);
      setSavedJson(template);
      setLoading(false);
      return;
    }
    if (activeSelectedScope === null || activeSelectedName === null) {
      setDetail(null);
      setLoadedKey(null);
      setRawJson("");
      setSavedJson("");
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    const currentKey = `${activeSelectedScope}:${activeSelectedName}:${discardTick}`;
    setLoading(true);
    api
      .hook(activeSelectedScope, activeSelectedName, controller.signal)
      .then((data) => {
        const text = JSON.stringify(data.definition, null, 2);
        setDetail(data);
        setLoadedKey(currentKey);
        setRawJson(text);
        setSavedJson(text);
        setLoading(false);
      })
      .catch((failure) => {
        if (!isAbort(failure)) {
          setLoadedKey(currentKey);
          setError(errorMessage(failure));
          setLoading(false);
        }
      });
    return () => controller.abort();
  }, [api, activeSelectedScope, activeSelectedName, creatingScope, discardTick]);

  const effectiveLoading = loading || (requestKey !== null && loadedKey !== requestKey);
  const activeScope: HookScope = creating ? newScope : (selected?.scope ?? "worker");
  const scopeBlocked = activeScope === "server" && !serverAvailable;
  const isDirty = !effectiveLoading && !scopeBlocked && (creating ? newName.trim() !== "" || rawJson !== savedJson : rawJson !== savedJson);

  useEffect(() => {
    onDirtyChange?.(isDirty);
  }, [isDirty, onDirtyChange]);

  if (!creating && !selected) {
    return (
      <section className="admin-surface">
        <EmptyState icon="refresh" title={t("web.hooks_select_hint")} />
      </section>
    );
  }

  const activeName = creating ? newName.trim() : (selected?.name ?? "");
  const hasRedacted = rawJson.includes("<redacted>");

  const def = detail?.definition;
  const summaryName = readString(def, "name");
  const summaryMode = readString(def, "mode");
  const summaryEnabled = readBoolean(def, "enabled");
  const summaryEvents = readStringArray(readRecord(def, "match"), "events");
  const envRefs = detail?.env_references ? Object.entries(detail.env_references).filter(([, vars]) => vars.length > 0) : [];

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
    const parsed = parseJsonObject(rawJson, t);
    if (!parsed.ok) {
      setError(parsed.error);
      return;
    }
    setSaving(true);
    try {
      const saved = await api.saveHook(activeScope, activeName, parsed.value);
      const text = JSON.stringify(saved.hook.definition, null, 2);
      setDetail(saved.hook);
      setRawJson(text);
      setSavedJson(text);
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
      onDirtyChange?.(false);
      onToast({ kind: "success", text: t("web.hooks_deleted", selected.name) });
      onDeleted();
    } catch (failure) {
      setError(errorMessage(failure));
    } finally {
      setSaving(false);
    }
  };

  return (
    <section className="admin-detail-pane" aria-label={creating ? t("web.hooks_new") : activeName}>
      {onBack && (
        <div className="admin-back-row">
          <Button variant="text" size="sm" icon="back" onClick={onBack}>
            {t("web.hooks_back_list")}
          </Button>
        </div>
      )}

      <div className="admin-detail-head">
        <div className="admin-detail-title-group">
          <h2 className="admin-detail-title">{creating ? t("web.hooks_new") : activeName}</h2>
          <span className="admin-pill admin-pill-muted">{t(`web.hooks_scope_${activeScope}`)}</span>
          {summaryMode !== undefined && <span className="admin-pill admin-pill-muted">{summaryMode}</span>}
        </div>
        <div className="admin-page-actions">
          {!creating && (
            <Button variant="secondary" size="sm" disabled={scopeBlocked || saving} onClick={() => setConfirmDelete(true)}>
              {t("web.delete")}
            </Button>
          )}
          <Button variant="primary" size="sm" disabled={scopeBlocked || saving || effectiveLoading} busy={saving} onClick={() => void save()}>
            {saving ? t("actions.running") : t("web.save")}
          </Button>
        </div>
      </div>

      {creating && (
        <div className="admin-surface">
          <div className="admin-inline-fields">
            <TextField
              label={t("web.hooks_name_label")}
              value={newName}
              placeholder="my-hook"
              onChange={setNewName}
            />
            <SelectMenu
              label={t("web.hooks_scope_label")}
              value={newScope}
              onChange={(value) => {
                const next = value as HookScope;
                if (next === newScope) {
                  return;
                }
                if (rawJson !== savedJson) {
                  setPendingNewScope(next);
                  return;
                }
                const nextTemplate = defaultHookJson(next, newName);
                setNewScope(next);
                setRawJson(nextTemplate);
                setSavedJson(nextTemplate);
              }}
              options={[
                { value: "worker", label: t("web.hooks_scope_worker") },
                { value: "server", label: t("web.hooks_scope_server"), disabled: !serverAvailable },
              ]}
            />
          </div>
        </div>
      )}

      {!creating && detail && (
        <GroupedList title={t("web.admin_summary_title")}>
          {summaryName !== undefined && (
            <ListRow
              className="admin-summary-row"
              title={t("web.admin_summary_name")}
              trailing={<span className="admin-summary-value admin-mono">{summaryName}</span>}
            />
          )}
          <ListRow
            className="admin-summary-row"
            title={t("web.hooks_summary_scope")}
            trailing={<span className="admin-pill admin-pill-muted">{t(`web.hooks_scope_${detail.scope}`)}</span>}
          />
          {summaryMode !== undefined && (
            <ListRow
              className="admin-summary-row"
              title={t("web.hooks_summary_mode")}
              trailing={<span className="admin-summary-value admin-mono">{summaryMode}</span>}
            />
          )}
          {summaryEnabled !== undefined && (
            <ListRow
              className="admin-summary-row"
              title={t("web.hooks_summary_enabled")}
              trailing={
                <span className={summaryEnabled ? "admin-pill admin-pill-ok" : "admin-pill admin-pill-muted"}>
                  <Icon name={summaryEnabled ? "check" : "circle-dashed"} size={13} />
                  <span>{summaryEnabled ? t("web.opt_enabled") : t("web.opt_disabled")}</span>
                </span>
              }
            />
          )}
          {summaryEvents !== undefined && (
            <ListRow
              className="admin-summary-row"
              title={t("web.hooks_summary_events")}
              trailing={
                <span className="admin-summary-chips">
                  {summaryEvents.map((eventName) => (
                    <code key={eventName} className="admin-pill admin-mono">
                      {eventName}
                    </code>
                  ))}
                </span>
              }
            />
          )}
          {envRefs.length > 0 && (
            <ListRow
              className="admin-summary-row"
              title={t("web.hooks_env_refs_title")}
              subtitle={
                <div className="admin-env-list">
                  {envRefs.map(([fieldPath, vars]) => (
                    <div key={fieldPath} className="admin-env-row">
                      <code className="admin-mono">{fieldPath}</code>
                      <span className="admin-env-vars">
                        {vars.map((varName) => (
                          <code key={varName} className="admin-pill admin-mono">
                            {`\${${varName}}`}
                          </code>
                        ))}
                      </span>
                    </div>
                  ))}
                </div>
              }
            />
          )}
        </GroupedList>
      )}

      <JsonDefinition
        title={t("web.admin_definition_title")}
        label={t("web.hooks_json_label")}
        value={rawJson}
        onChange={setRawJson}
        readOnly={scopeBlocked}
        loading={effectiveLoading}
        rows={14}
        dirty={isDirty}
        error={error}
        issues={issues}
        notice={!creating && hasRedacted ? <Banner tone="info">{t("web.hooks_redacted_notice")}</Banner> : undefined}
      />

      {!creating && selected && <HookTestPanel api={api} scope={selected.scope} name={selected.name} />}

      {confirmDelete && selected && (
        <AlertDialog
          title={t("web.hooks_delete_title")}
          description={t("web.hooks_delete_body", selected.name)}
          confirmLabel={t("web.delete")}
          danger
          busy={saving}
          onClose={() => setConfirmDelete(false)}
          onConfirm={() => void remove()}
        />
      )}

      {pendingNewScope !== null && (
        <AlertDialog
          title={t("web.admin_unsaved_title")}
          description={t("web.admin_unsaved_body")}
          confirmLabel={t("web.opt_unsaved_discard")}
          cancelLabel={t("web.opt_unsaved_keep")}
          danger
          onClose={() => setPendingNewScope(null)}
          onConfirm={() => {
            const next = pendingNewScope;
            const nextTemplate = defaultHookJson(next, newName);
            setPendingNewScope(null);
            setNewScope(next);
            setRawJson(nextTemplate);
            setSavedJson(nextTemplate);
          }}
        />
      )}
    </section>
  );
}
