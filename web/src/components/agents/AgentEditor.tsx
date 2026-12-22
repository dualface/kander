import { useEffect, useState } from "react";
import { ApiError, errorMessage, isAbort, type ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { AgentCheckResponse, AgentDetailResponse, AgentSource, ValidationIssue } from "../../typesSettings";
import { AlertDialog, Banner, Button, EmptyState, GroupedList, Icon, ListRow, Switch, TextField, type IconName, type ToastMessage } from "../../ui";
import { JsonDefinition, parseJsonObject, readRecord, readString } from "../settings/JsonDefinition";

interface AgentEditorProps {
  api: ApiClient;
  selectedName: string | null;
  creating: boolean;
  discardTick?: number;
  onBack?: () => void;
  onDirtyChange?: (dirty: boolean) => void;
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

function checkStepMeta(status: string): { icon: IconName; pillClass: string; key: string | null } {
  const normalized = status.toLowerCase();
  switch (normalized) {
    case "pass":
    case "ok":
      return { icon: "check", pillClass: "admin-pill admin-pill-ok", key: "web.agents_step_pass" };
    case "warn":
    case "warning":
      return { icon: "warning", pillClass: "admin-pill admin-pill-attention", key: "web.agents_step_warn" };
    case "fail":
    case "failed":
    case "error":
      return { icon: "error", pillClass: "admin-pill admin-pill-error", key: "web.agents_step_fail" };
    case "skip":
    case "skipped":
      return { icon: "circle-dashed", pillClass: "admin-pill admin-pill-muted", key: "web.agents_step_skip" };
    default:
      return { icon: "info", pillClass: "admin-pill admin-pill-info", key: null };
  }
}

export function AgentEditor({
  api,
  selectedName,
  creating,
  discardTick = 0,
  onBack,
  onDirtyChange,
  onSaved,
  onDeleted,
  onToast,
}: AgentEditorProps) {
  const { t } = useI18n();
  const [detail, setDetail] = useState<AgentDetailResponse | null>(null);
  const [loadedKey, setLoadedKey] = useState<string | null>(null);
  const [viewBuiltinFor, setViewBuiltinFor] = useState<string | null>(null);
  const [newName, setNewName] = useState("");
  const [rawJson, setRawJson] = useState("");
  const [savedJson, setSavedJson] = useState("");
  const [editingOverride, setEditingOverride] = useState(false);
  const [loading, setLoading] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState("");
  const [issues, setIssues] = useState<ValidationIssue[]>([]);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [confirmSwitchBuiltin, setConfirmSwitchBuiltin] = useState(false);
  const [probeDiscovery, setProbeDiscovery] = useState(false);
  const [checking, setChecking] = useState(false);
  const [checkError, setCheckError] = useState("");
  const [checkResult, setCheckResult] = useState<AgentCheckResponse | null>(null);

  const activeSelectedName = creating ? null : selectedName;
  const viewBuiltin = activeSelectedName !== null && viewBuiltinFor === activeSelectedName;
  const requestKey = activeSelectedName !== null ? `${activeSelectedName}:${viewBuiltin ? "builtin" : "active"}:${discardTick}` : null;

  useEffect(() => {
    setError("");
    setIssues([]);
    setCheckError("");
    setCheckResult(null);
    setConfirmDelete(false);
    setConfirmSwitchBuiltin(false);
    setEditingOverride(false);
    if (creating) {
      const template = NEW_AGENT_TEMPLATE("my-agent");
      setDetail(null);
      setLoadedKey(null);
      setViewBuiltinFor(null);
      setNewName("");
      setRawJson(template);
      setSavedJson(template);
      setLoading(false);
      return;
    }
    if (activeSelectedName === null) {
      setDetail(null);
      setLoadedKey(null);
      setRawJson("");
      setSavedJson("");
      setLoading(false);
      return;
    }
    const controller = new AbortController();
    const currentKey = `${activeSelectedName}:${viewBuiltin ? "builtin" : "active"}:${discardTick}`;
    setLoading(true);
    api
      .agent(activeSelectedName, viewBuiltin, controller.signal)
      .then((data) => {
        const text = data.raw || JSON.stringify(data.definition, null, 2);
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
  }, [api, activeSelectedName, creating, viewBuiltin, discardTick]);

  const effectiveLoading = loading || (requestKey !== null && loadedKey !== requestKey);
  const isPureBuiltin = !creating && detail !== null && detail.source === "embedded" && !detail.overridden;
  const isReadOnly = !creating && (viewBuiltin || (isPureBuiltin && !editingOverride));
  const isDirty = !effectiveLoading && !isReadOnly && (creating ? newName.trim() !== "" || rawJson !== savedJson : rawJson !== savedJson);

  useEffect(() => {
    onDirtyChange?.(isDirty);
  }, [isDirty, onDirtyChange]);

  if (!creating && !selectedName) {
    return (
      <section className="admin-surface">
        <EmptyState icon="settings" title={t("web.agents_select_hint")} />
      </section>
    );
  }

  const targetName = creating ? newName.trim() : (selectedName ?? "");
  const def = detail?.definition;
  const summaryName = readString(def, "name");
  const summaryFilePath = detail && detail.path.trim() !== "" ? detail.path : undefined;
  const summaryExecutable = readString(def, "path");
  const summarySessionMode = readString(readRecord(def, "session"), "mode");

  const save = async () => {
    setError("");
    setIssues([]);
    if (targetName === "") {
      setError(t("web.agents_name_required"));
      return;
    }
    const parsed = parseJsonObject(rawJson, t);
    if (!parsed.ok) {
      setError(parsed.error);
      return;
    }
    setSaving(true);
    try {
      const saved = await api.saveAgent(targetName, parsed.value);
      const text = saved.raw || JSON.stringify(saved.definition, null, 2);
      setDetail(saved);
      setRawJson(text);
      setSavedJson(text);
      setEditingOverride(false);
      setViewBuiltinFor(null);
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
      onDirtyChange?.(false);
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
    setCheckError("");
    try {
      const result = await api.checkAgent(selectedName, probeDiscovery);
      setCheckResult(result);
    } catch (failure) {
      setCheckError(errorMessage(failure));
    } finally {
      setChecking(false);
    }
  };

  const toggleBuiltin = () => {
    if (!selectedName) {
      return;
    }
    if (!viewBuiltin && isDirty) {
      setConfirmSwitchBuiltin(true);
      return;
    }
    setViewBuiltinFor(viewBuiltin ? null : selectedName);
  };

  return (
    <section className="admin-detail-pane" aria-label={creating ? t("web.agents_new") : targetName}>
      {onBack && (
        <div className="admin-back-row">
          <Button variant="text" size="sm" icon="back" onClick={onBack}>
            {t("web.agents_back_list")}
          </Button>
        </div>
      )}

      <div className="admin-detail-head">
        <div className="admin-detail-title-group">
          <h2 className="admin-detail-title">{creating ? t("web.agents_new") : targetName}</h2>
          {detail && (
            <span className={sourcePillClass(detail.source)}>
              {t(`web.agents_src_${detail.source.replace(/-/g, "_")}`)}
            </span>
          )}
        </div>
        <div className="admin-page-actions">
          {!creating && detail?.overridden && (
            <Button variant="secondary" size="sm" onClick={toggleBuiltin}>
              {viewBuiltin ? t("web.agents_view_override") : t("web.agents_view_builtin")}
            </Button>
          )}
          {!creating && isPureBuiltin && !editingOverride && (
            <Button variant="secondary" size="sm" onClick={() => setEditingOverride(true)}>
              {t("web.agents_customize")}
            </Button>
          )}
          {!creating && (
            <Button
              variant="secondary"
              size="sm"
              disabled={isPureBuiltin || saving}
              title={isPureBuiltin ? t("web.agents_builtin_readonly") : undefined}
              onClick={() => setConfirmDelete(true)}
            >
              {detail?.overridden ? t("web.agents_restore_builtin") : t("web.delete")}
            </Button>
          )}
          {!isReadOnly && (
            <Button variant="primary" size="sm" disabled={saving || effectiveLoading} busy={saving} onClick={() => void save()}>
              {saving ? t("actions.running") : t("web.save")}
            </Button>
          )}
        </div>
      </div>

      {creating && (
        <div className="admin-surface">
          <TextField
            label={t("web.agents_name_label")}
            value={newName}
            placeholder="my-agent"
            onChange={setNewName}
          />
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
            title={t("web.admin_summary_source")}
            trailing={
              <span className={sourcePillClass(detail.source)}>
                {t(`web.agents_src_${detail.source.replace(/-/g, "_")}`)}
              </span>
            }
          />
          {summaryFilePath !== undefined && (
            <ListRow
              className="admin-summary-row"
              title={t("web.agents_summary_path")}
              trailing={<span className="admin-summary-value admin-mono">{summaryFilePath}</span>}
            />
          )}
          {summaryExecutable !== undefined && (
            <ListRow
              className="admin-summary-row"
              title={t("web.agents_summary_executable")}
              trailing={<span className="admin-summary-value admin-mono">{summaryExecutable}</span>}
            />
          )}
          {summarySessionMode !== undefined && (
            <ListRow
              className="admin-summary-row"
              title={t("web.agents_summary_session_mode")}
              trailing={<span className="admin-summary-value admin-mono">{summarySessionMode}</span>}
            />
          )}
        </GroupedList>
      )}

      <JsonDefinition
        title={t("web.admin_definition_title")}
        label={t("web.agents_json_label")}
        value={rawJson}
        onChange={setRawJson}
        readOnly={isReadOnly}
        loading={effectiveLoading}
        dirty={isDirty}
        error={error}
        issues={issues}
        notice={
          !creating && isReadOnly ? (
            <Banner tone="info">
              {viewBuiltin ? t("web.agents_viewing_builtin_notice") : t("web.agents_readonly_notice")}
            </Banner>
          ) : undefined
        }
      />

      {!creating && selectedName && (
        <section className="admin-section" aria-label={t("web.agents_check_title")}>
          <div className="admin-section-head">
            <h3 className="admin-section-title">{t("web.agents_check_title")}</h3>
          </div>
          <div className="admin-surface">
            <div className="admin-toolbar">
              <Switch
                checked={probeDiscovery}
                onChange={setProbeDiscovery}
                label={t("web.agents_probe_discovery")}
              />
              <Button variant="secondary" size="sm" icon="play" disabled={checking} busy={checking} onClick={() => void runCheck()}>
                {checking ? t("actions.running") : t("web.agents_check_button")}
              </Button>
            </div>

            {checkError !== "" && <Banner tone="error">{checkError}</Banner>}

            {checkResult !== null && (
              <div className="admin-detail-pane" role="status">
                <Banner tone={checkResult.passed ? "success" : "error"}>
                  <span>
                    {checkResult.passed
                      ? t("web.agents_check_passed", checkResult.agent)
                      : t("web.agents_check_failed", checkResult.agent)}
                    {checkResult.error ? `: ${checkResult.error}` : ""}
                  </span>
                </Banner>
                {checkResult.steps.length > 0 && (
                  <ul className="admin-probe-steps">
                    {checkResult.steps.map((step) => {
                      const meta = checkStepMeta(step.status);
                      return (
                        <li key={step.name} className="admin-probe-step">
                          <span className={meta.pillClass}>
                            <Icon name={meta.icon} size={14} />
                            <span>{meta.key ? t(meta.key) : step.status}</span>
                          </span>
                          <span className="admin-probe-step-name">{step.name}</span>
                          <span className="admin-probe-step-detail">{step.detail}</span>
                        </li>
                      );
                    })}
                  </ul>
                )}
                {checkResult.preview && (
                  <pre className="admin-code-preview">{JSON.stringify(checkResult.preview, null, 2)}</pre>
                )}
              </div>
            )}
          </div>
        </section>
      )}

      {confirmDelete && selectedName && (
        <AlertDialog
          title={detail?.overridden ? t("web.agents_restore_builtin") : t("web.agents_delete_title")}
          description={detail?.overridden ? t("web.agents_restore_body", selectedName) : t("web.agents_delete_body", selectedName)}
          confirmLabel={detail?.overridden ? t("web.agents_restore_builtin") : t("web.delete")}
          danger
          busy={saving}
          onClose={() => setConfirmDelete(false)}
          onConfirm={() => void remove()}
        />
      )}

      {confirmSwitchBuiltin && (
        <AlertDialog
          title={t("web.admin_unsaved_title")}
          description={t("web.admin_unsaved_body")}
          confirmLabel={t("web.opt_unsaved_discard")}
          cancelLabel={t("web.opt_unsaved_keep")}
          danger
          onClose={() => setConfirmSwitchBuiltin(false)}
          onConfirm={() => {
            setConfirmSwitchBuiltin(false);
            onDirtyChange?.(false);
            setViewBuiltinFor(selectedName);
          }}
        />
      )}
    </section>
  );
}
