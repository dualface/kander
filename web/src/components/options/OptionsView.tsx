import { useCallback, useEffect, useMemo, useRef, useState, type MutableRefObject, type ReactNode } from "react";
import { ApiError, errorMessage, isAbort, type ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { OptionChange, OptionField, OptionScope, OptionsCatalog, SettingsSection } from "../../typesSettings";
import { AlertDialog, Banner, Button, Disclosure, GroupedList, SegmentedControl, type ToastMessage } from "../../ui";
import { groupOptionFields } from "./fieldGroups";
import { dependentAgentFieldId, formatFieldText, formatIgnoredReason } from "./fieldLabels";
import { OptionFieldRow } from "./OptionFieldRow";
import { SaveBar, UnsavedChangesDialog } from "./SaveBar";
import { WorkflowFlowPanel } from "./WorkflowFlowPanel";

export interface OptionsController {
  save: () => Promise<boolean>;
  discard: () => void;
}

interface OptionsViewProps {
  api: ApiClient;
  project: string;
  section: SettingsSection;
  sectionIds: readonly string[];
  readOnly?: boolean;
  refreshTick?: number;
  discardTick?: number;
  leadingContent?: ReactNode;
  controllerRef?: MutableRefObject<OptionsController | null>;
  onDirtyChange: (dirty: boolean) => void;
  onToast: (toast: ToastMessage) => void;
}

function fieldMap(catalog: OptionsCatalog | null): Map<string, OptionField> {
  const map = new Map<string, OptionField>();
  if (!catalog) {
    return map;
  }
  for (const section of catalog.sections) {
    for (const field of section.fields) {
      map.set(field.id, field);
    }
  }
  return map;
}

function pruneMatchingDrafts(
  current: Record<string, string | boolean | number>,
  fieldsById: Map<string, OptionField>,
  appliedValues?: Record<string, string | boolean | number>,
): Record<string, string | boolean | number> {
  const next = { ...current };
  for (const [id, draftValue] of Object.entries(next)) {
    const field = fieldsById.get(id);
    if (!field) {
      continue;
    }
    const baseline =
      appliedValues && field.policy_backed && Object.prototype.hasOwnProperty.call(appliedValues, id)
        ? appliedValues[id]
        : field.value;
    if (draftValue === baseline) {
      delete next[id];
    }
  }
  return next;
}

export function OptionsView({
  api,
  project,
  section,
  sectionIds,
  readOnly = false,
  refreshTick = 0,
  discardTick = 0,
  leadingContent,
  controllerRef,
  onDirtyChange,
  onToast,
}: OptionsViewProps) {
  const { t } = useI18n();
  const [scope, setScope] = useState<OptionScope>(readOnly ? "global" : "project");
  const [loadedCatalog, setCatalog] = useState<OptionsCatalog | null>(null);
  const catalog = loadedCatalog?.scope === scope ? loadedCatalog : null;
  const [drafts, setDrafts] = useState<Record<string, string | boolean | number>>({});
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const savingRef = useRef(false);
  const [error, setError] = useState("");
  const [policyConflict, setPolicyConflict] = useState(false);
  const [pendingScope, setPendingScope] = useState<OptionScope | null>(null);
  const [resetSection, setResetSection] = useState<string | null>(null);
  const [flowTick, setFlowTick] = useState(0);
  const [reloadTick, setReloadTick] = useState(0);

  const fieldsById = useMemo(() => fieldMap(catalog), [catalog]);

  const changes = useMemo<OptionChange[]>(() => {
    const list: OptionChange[] = [];
    for (const [id, value] of Object.entries(drafts)) {
      const original = fieldsById.get(id);
      if (original && original.value !== value) {
        list.push({ id, value });
      }
    }
    return list;
  }, [drafts, fieldsById]);

  const dirtyIds = useMemo(() => new Set(changes.map((item) => item.id)), [changes]);
  const isDirty = changes.length > 0;

  useEffect(() => {
    onDirtyChange(isDirty);
    return () => onDirtyChange(false);
  }, [isDirty, onDirtyChange]);

  useEffect(() => {
    if (discardTick > 0) {
      setDrafts({});
    }
  }, [discardTick]);

  const loadCatalog = useCallback(
    async (targetScope: OptionScope, signal?: AbortSignal) => {
      setLoading(true);
      setError("");
      setPolicyConflict(false);
      try {
        const data = await api.options(targetScope, project, signal);
        setCatalog(data);
        setDrafts({});
        setLoading(false);
      } catch (failure) {
        if (!isAbort(failure)) {
          setError(errorMessage(failure));
          setLoading(false);
        }
      }
    },
    [api, project],
  );

  useEffect(() => {
    if (readOnly && scope === "project") {
      setDrafts({});
      setScope("global");
    }
  }, [readOnly, scope]);

  useEffect(() => {
    const controller = new AbortController();
    void loadCatalog(scope, controller.signal);
    return () => controller.abort();
  }, [scope, reloadTick, refreshTick, loadCatalog]);

  const requestScopeChange = (next: OptionScope) => {
    if (next === scope) {
      return;
    }
    if (isDirty) {
      setPendingScope(next);
      return;
    }
    setScope(next);
  };

  const onFieldChange = (id: string, value: string | boolean | number) => {
    const original = fieldsById.get(id);
    setDrafts((current) => {
      const next = { ...current };
      if (!savingRef.current && original && original.value === value) {
        delete next[id];
      } else {
        next[id] = value;
      }
      return next;
    });
  };

  const save = useCallback(async (): Promise<boolean> => {
    if (!catalog || changes.length === 0) {
      return true;
    }
    if (savingRef.current) {
      return false;
    }
    savingRef.current = true;
    setSaving(true);
    setError("");
    setPolicyConflict(false);
    const submittedChanges = changes;
    const touchesPolicy = submittedChanges.some((item) => fieldsById.get(item.id)?.policy_backed);
    try {
      const result = await api.saveOptions({
        scope,
        project: scope === "project" ? project : undefined,
        expected_policy_revision: touchesPolicy ? catalog.policy_revision : undefined,
        changes: submittedChanges,
      });
      setCatalog(result);
      setDrafts({});
      setFlowTick((value) => value + 1);
      onToast({ kind: "success", text: result.policy_written ? t("web.opt_saved_with_policy") : t("web.opt_saved") });
      return true;
    } catch (failure) {
      if (failure instanceof ApiError && failure.code === "policy_revision_conflict") {
        setPolicyConflict(true);
        setDrafts((current) => pruneMatchingDrafts(current, fieldsById));
        setError(t("web.opt_policy_conflict"));
      } else if (failure instanceof ApiError && failure.policyWritten) {
        const appliedValues = failure.policyValues ?? {};
        const nextRevision = failure.policyRevision ?? catalog.policy_revision;
        setCatalog((current) => {
          if (!current) {
            return current;
          }
          return {
            ...current,
            policy_revision: nextRevision,
            policy: current.policy ? { ...current.policy, revision: nextRevision } : current.policy,
            sections: current.sections.map((sec) => ({
              ...sec,
              fields: sec.fields.map((field) =>
                field.policy_backed && Object.prototype.hasOwnProperty.call(appliedValues, field.id)
                  ? { ...field, value: appliedValues[field.id] }
                  : field,
              ),
            })),
          };
        });
        setDrafts((current) => pruneMatchingDrafts(current, fieldsById, appliedValues));
        setFlowTick((value) => value + 1);
        setError(errorMessage(failure));
      } else {
        setDrafts((current) => pruneMatchingDrafts(current, fieldsById));
        setError(errorMessage(failure));
      }
      return false;
    } finally {
      savingRef.current = false;
      setSaving(false);
    }
  }, [api, catalog, changes, fieldsById, onToast, project, scope, t]);

  const discard = useCallback(() => {
    const active = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    const fromSaveBar = active !== null && active.closest(".settings-savebar") !== null;
    setDrafts({});
    if (fromSaveBar) {
      requestAnimationFrame(() => {
        const target = document.querySelector<HTMLElement>(
          '.settings-content-inner button:not(:disabled), .settings-content-inner input:not(:disabled), .settings-content-inner [role="switch"]:not(:disabled)',
        );
        target?.focus();
      });
    }
  }, []);

  useEffect(() => {
    if (!controllerRef) {
      return;
    }
    controllerRef.current = { save, discard };
    return () => {
      controllerRef.current = null;
    };
  }, [controllerRef, save, discard]);

  const confirmReset = async () => {
    if (resetSection === null) {
      return;
    }
    setSaving(true);
    setError("");
    try {
      const result = await api.resetProjectOptions({
        project,
        section: resetSection === "" ? undefined : resetSection,
      });
      setCatalog(result);
      setDrafts({});
      setResetSection(null);
      setFlowTick((value) => value + 1);
      onToast({ kind: "success", text: t("web.opt_reset_done") });
    } catch (failure) {
      setError(errorMessage(failure));
    } finally {
      setSaving(false);
    }
  };

  const visibleSections = useMemo(
    () => (catalog ? catalog.sections.filter((sec) => sectionIds.includes(sec.id)) : []),
    [catalog, sectionIds],
  );

  const visibleFields = useMemo(() => visibleSections.flatMap((sec) => sec.fields), [visibleSections]);
  const groups = useMemo(() => groupOptionFields(sectionIds, visibleFields, t), [sectionIds, visibleFields, t]);

  const overriddenSections = useMemo(
    () => visibleSections.filter((sec) => sec.has_overrides),
    [visibleSections],
  );

  const resetPreviewFields = useMemo(() => {
    if (!catalog || resetSection === null) {
      return [];
    }
    const targetSections =
      resetSection === "" ? catalog.sections : catalog.sections.filter((sec) => sec.id === resetSection);
    return targetSections.flatMap((sec) => sec.fields.filter((field) => field.overridden));
  }, [catalog, resetSection]);

  const scopeOptions = useMemo(
    () => [
      { value: "project" as const, label: t("web.opt_scope_project"), disabled: readOnly },
      { value: "global" as const, label: t("web.opt_scope_global") },
    ],
    [readOnly, t],
  );

  const showFlowPanel = sectionIds.includes("review");

  return (
    <div
      className={isDirty ? "settings-embedded-page settings-has-savebar" : "settings-embedded-page"}
      aria-label={t(`web.settings_sec_${section}`)}
    >
      <div className="settings-section-head">
        <h2 className="settings-section-title">{t(`web.settings_sec_${section}`)}</h2>
        <SegmentedControl
          label={t("web.opt_scope_label")}
          value={scope}
          options={scopeOptions}
          onChange={requestScopeChange}
        />
      </div>

      {policyConflict && (
        <Banner
          tone="error"
          action={
            <Button variant="secondary" size="sm" onClick={() => setReloadTick((value) => value + 1)}>
              {t("web.opt_reload")}
            </Button>
          }
        >
          {t("web.opt_policy_conflict")}
        </Banner>
      )}

      {!policyConflict && error !== "" && <Banner tone="error">{error}</Banner>}

      {catalog && catalog.warnings.length > 0 && (
        <Banner tone="warning">
          <ul className="settings-warning-list" aria-label={t("web.warnings_title")}>
            {catalog.warnings.map((warning, idx) => (
              <li key={`${warning.level}-${idx}`}>{warning.text}</li>
            ))}
          </ul>
        </Banner>
      )}

      {leadingContent}

      {loading && catalog === null ? (
        <p className="muted state-box">{t("web.loading")}</p>
      ) : (
        groups.map((group) => (
          <GroupedList key={group.id} title={group.title}>
            {group.fields.map((field) => {
              const hasDraft = Object.prototype.hasOwnProperty.call(drafts, field.id);
              const currentValue = hasDraft ? drafts[field.id] : field.value;
              const dirty = hasDraft && currentValue !== field.value;
              const agentDep = dependentAgentFieldId(field);
              const pendingUpdate = !hasDraft && agentDep !== null && dirtyIds.has(agentDep);
              return (
                <OptionFieldRow
                  key={field.id}
                  field={field}
                  value={currentValue}
                  dirty={dirty}
                  pendingUpdate={pendingUpdate}
                  policyRevision={catalog?.policy_revision ?? 0}
                  onChange={onFieldChange}
                />
              );
            })}
          </GroupedList>
        ))
      )}

      {showFlowPanel && <WorkflowFlowPanel key={scope} scope={scope} api={api} refreshKey={flowTick} />}

      {catalog && catalog.ignored.length > 0 && (
        <div className="settings-ignored-box">
          <Disclosure title={t("web.opt_ignored_count", catalog.ignored.length)}>
            <ul className="settings-ignored-list">
              {catalog.ignored.map((item, idx) => (
                <li key={`${item.path}-${idx}`} className="settings-ignored-item">
                  <code className="settings-ignored-path">{item.path}</code>
                  <span className="settings-ignored-reason">{formatIgnoredReason(item.kind, t)}</span>
                </li>
              ))}
            </ul>
          </Disclosure>
        </div>
      )}

      {scope === "project" && !readOnly && catalog && (
        <div className="settings-reset-bar">
          {overriddenSections.map((sec) => (
            <Button
              key={sec.id}
              variant="secondary"
              size="sm"
              disabled={saving || loading}
              onClick={() => setResetSection(sec.id)}
            >
              {visibleSections.length > 1
                ? t("web.opt_reset_section_named", t(`web.opt_sec_${sec.id}`))
                : t("web.opt_reset_section")}
            </Button>
          ))}
          <Button variant="secondary" size="sm" disabled={saving || loading} onClick={() => setResetSection("")}>
            {t("web.opt_reset_all")}
          </Button>
        </div>
      )}

      <SaveBar
        count={changes.length}
        saving={saving}
        disabled={scope === "project" && readOnly}
        onSave={() => void save()}
        onDiscard={discard}
      />

      {pendingScope !== null && (
        <UnsavedChangesDialog
          busy={saving}
          onSave={async () => {
            const target = pendingScope;
            const ok = await save();
            setPendingScope(null);
            if (ok) {
              setScope(target);
            }
          }}
          onDiscard={() => {
            const target = pendingScope;
            setPendingScope(null);
            setDrafts({});
            setScope(target);
          }}
          onKeepEditing={() => setPendingScope(null)}
        />
      )}

      {resetSection !== null && (
        <AlertDialog
          title={t("web.opt_reset_title")}
          description={
            resetSection === ""
              ? t("web.opt_reset_all_body")
              : t("web.opt_reset_section_body", t(`web.opt_sec_${resetSection}`))
          }
          confirmLabel={t("web.opt_reset_confirm")}
          danger
          busy={saving}
          onClose={() => setResetSection(null)}
          onConfirm={() => void confirmReset()}
        >
          {(resetSection === "" || resetSection === "interface") && (
            <p className="settings-reset-scope-note">{t("web.opt_reset_tui_note")}</p>
          )}
          {resetPreviewFields.length > 0 && (
            <div className="settings-reset-preview">
              <p className="settings-reset-preview-heading">{t("web.opt_reset_list_heading")}</p>
              <ul className="settings-reset-list">
                {resetPreviewFields.map((field) => {
                  const label = formatFieldText(field, t);
                  return (
                    <li key={field.id} className="settings-reset-list-item">
                      <span>{label.accessibleLabel}</span>
                      {label.known && <code className="option-row-key">{field.id}</code>}
                    </li>
                  );
                })}
              </ul>
            </div>
          )}
        </AlertDialog>
      )}
    </div>
  );
}
