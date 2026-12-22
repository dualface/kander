import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { ApiError, errorMessage, isAbort, type ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { OptionChange, OptionField, OptionScope, OptionsCatalog } from "../../typesM2";
import { AlertDialog, type ToastMessage } from "../../ui";
import { OptionFieldRow } from "./OptionFieldRow";
import { WorkflowFlowPanel } from "./WorkflowFlowPanel";

interface OptionsViewProps {
  api: ApiClient;
  project: string;
  readOnly?: boolean;
  refreshTick?: number;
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

export function OptionsView({ api, project, readOnly = false, refreshTick = 0, onDirtyChange, onToast }: OptionsViewProps) {
  const { t } = useI18n();
  const [scope, setScope] = useState<OptionScope>(readOnly ? "global" : "project");
  const [sectionId, setSectionId] = useState<string>("interface");
  const [catalog, setCatalog] = useState<OptionsCatalog | null>(null);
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

  const isDirty = changes.length > 0;

  useEffect(() => {
    onDirtyChange(isDirty);
    return () => onDirtyChange(false);
  }, [isDirty, onDirtyChange]);

  const loadCatalog = useCallback(
    async (targetScope: OptionScope, signal?: AbortSignal) => {
      setLoading(true);
      setError("");
      setPolicyConflict(false);
      try {
        const data = await api.options(targetScope, project, signal);
        setCatalog(data);
        setDrafts({});
        setSectionId((current) => (data.sections.length > 0 && !data.sections.some((sec) => sec.id === current) ? data.sections[0].id : current));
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

  const save = async () => {
    if (!catalog || changes.length === 0) {
      return;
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
            sections: current.sections.map((section) => ({
              ...section,
              fields: section.fields.map((field) =>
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
    } finally {
      savingRef.current = false;
      setSaving(false);
    }
  };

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

  const activeSection = catalog?.sections.find((sec) => sec.id === sectionId) ?? catalog?.sections[0] ?? null;

  return (
    <main className="page-shell" aria-label={t("web.nav_options")}>
      <div className="page-head">
        <div>
          <h1 className="page-title">{t("web.opt_title")}</h1>
          <p className="muted">{t("web.opt_subtitle")}</p>
        </div>
        <div className="page-actions">
          <div className="segmented" role="tablist" aria-label={t("web.opt_scope_label")}>
            {(["project", "global"] as const).map((item) => (
              <button
                key={item}
                type="button"
                role="tab"
                aria-selected={scope === item}
                disabled={item === "project" && readOnly}
                className={scope === item ? "segment segment-active" : "segment"}
                onClick={() => requestScopeChange(item)}
              >
                {t(`web.opt_scope_${item}`)}
              </button>
            ))}
          </div>
          {scope === "project" && (
            <button type="button" className="button" disabled={readOnly || saving || loading} onClick={() => setResetSection("")}>
              {t("web.opt_reset_all")}
            </button>
          )}
          <button type="button" className="button button-primary" disabled={(scope === "project" && readOnly) || !isDirty || saving} aria-busy={saving} onClick={() => void save()}>
            {saving ? t("actions.running") : t("web.opt_save")}
          </button>
        </div>
      </div>

      {isDirty && (
        <div className="banner banner-warning" role="status">
          <span>{t("web.opt_unsaved_count", changes.length)}</span>
          <button type="button" className="button button-quiet" onClick={() => setDrafts({})}>
            {t("web.opt_discard")}
          </button>
        </div>
      )}

      {policyConflict && (
        <div className="banner banner-error banner-row" role="alert">
          <span>{t("web.opt_policy_conflict")}</span>
          <button type="button" className="button" onClick={() => setReloadTick((value) => value + 1)}>
            {t("web.opt_reload")}
          </button>
        </div>
      )}

      {!policyConflict && error !== "" && (
        <div className="banner banner-error" role="alert">
          {error}
        </div>
      )}

      {catalog && catalog.ignored.length > 0 && (
        <div className="banner banner-info" role="status">
          {t("web.opt_ignored_notice", catalog.ignored.map((item) => item.path).join(", "))}
        </div>
      )}

      {catalog && catalog.warnings.length > 0 && (
        <ul className="banner banner-warning" aria-label={t("web.warnings_title")}>
          {catalog.warnings.map((warning, idx) => (
            <li key={`${warning.level}-${idx}`}>{warning.text}</li>
          ))}
        </ul>
      )}

      {loading && catalog === null ? (
        <p className="muted state-box">{t("web.loading")}</p>
      ) : (
        catalog && (
          <div className="options-layout">
            <nav className="section-nav" aria-label={t("web.opt_sections_label")}>
              {catalog.sections.map((section) => (
                <button
                  key={section.id}
                  type="button"
                  className={activeSection?.id === section.id ? "section-nav-item section-nav-active" : "section-nav-item"}
                  aria-current={activeSection?.id === section.id ? "true" : undefined}
                  onClick={() => setSectionId(section.id)}
                >
                  <span>{t(`web.opt_sec_${section.id}`)}</span>
                  {section.has_overrides && <span className="badge">{t("web.opt_source_project")}</span>}
                </button>
              ))}
            </nav>

            <section className="panel-card options-form" aria-label={activeSection ? t(`web.opt_sec_${activeSection.id}`) : t("web.opt_title")}>
              {activeSection && (
                <>
                  <div className="panel-head">
                    <h2 className="panel-title">{t(`web.opt_sec_${activeSection.id}`)}</h2>
                    {scope === "project" && activeSection.has_overrides && (
                      <button type="button" className="button button-quiet" disabled={saving} onClick={() => setResetSection(activeSection.id)}>
                        {t("web.opt_reset_section")}
                      </button>
                    )}
                  </div>
                  <div className="option-list">
                    {activeSection.fields.map((field) => {
                      const hasDraft = Object.prototype.hasOwnProperty.call(drafts, field.id);
                      const currentValue = hasDraft ? drafts[field.id] : field.value;
                      return (
                        <OptionFieldRow
                          key={field.id}
                          field={field}
                          value={currentValue}
                          dirty={hasDraft && currentValue !== field.value}
                          policyRevision={catalog.policy_revision}
                          onChange={onFieldChange}
                        />
                      );
                    })}
                  </div>
                </>
              )}
            </section>
          </div>
        )
      )}

      <WorkflowFlowPanel api={api} refreshKey={flowTick} />

      {pendingScope !== null && (
        <AlertDialog
          title={t("web.opt_unsaved_title")}
          description={t("web.opt_unsaved_body")}
          confirmLabel={t("web.opt_discard_switch")}
          danger
          onClose={() => setPendingScope(null)}
          onConfirm={() => {
            const next = pendingScope;
            setPendingScope(null);
            setDrafts({});
            setScope(next);
          }}
        />
      )}

      {resetSection !== null && (
        <AlertDialog
          title={t("web.opt_reset_title")}
          description={resetSection === "" ? t("web.opt_reset_all_body") : t("web.opt_reset_section_body", t(`web.opt_sec_${resetSection}`))}
          confirmLabel={t("web.opt_reset_confirm")}
          danger
          busy={saving}
          onClose={() => setResetSection(null)}
          onConfirm={() => void confirmReset()}
        />
      )}
    </main>
  );
}
