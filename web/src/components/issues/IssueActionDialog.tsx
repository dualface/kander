import { useMemo, useState } from "react";
import { ApiError, errorMessage, type ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { IssueActionName, IssueDetailResponse } from "../../typesIssues";
import { SelectMenu, Sheet, Switch, type SelectOption } from "../../ui";
import { AgentLauncherFields } from "../AgentLauncherFields";
import importOptions from "./importOptions.json";

export interface IssueActionResult {
  text: string;
  taskId?: string;
}

interface IssueActionDialogProps {
  api: ApiClient;
  project: string;
  issue: IssueDetailResponse;
  action: IssueActionName;
  onClose: () => void;
  onDone: (result: IssueActionResult) => void;
}

function isSizeDecided(difficulty: string, scale: string): boolean {
  if (difficulty === "hard" || difficulty === "frontier" || scale === "L") {
    return true;
  }
  return (difficulty === "routine" || difficulty === "standard") && (scale === "S" || scale === "M");
}

export function IssueActionDialog({ api, project, issue, action, onClose, onDone }: IssueActionDialogProps) {
  const { t } = useI18n();
  const [cardType, setCardType] = useState("");
  const [difficulty, setDifficulty] = useState("");
  const [risk, setRisk] = useState("");
  const [scale, setScale] = useState("");
  const [large, setLarge] = useState(false);
  const [comments, setComments] = useState(true);
  const [agent, setAgent] = useState("");
  const [launcher, setLauncher] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const sizeDecided = isSizeDecided(difficulty, scale);

  const typeOptions = useMemo<SelectOption[]>(
    () => [
      { value: "", label: t("web.issues_default_backend") },
      ...importOptions.types.map((value) => ({ value, label: t(`web.type_${value}`) })),
    ],
    [t],
  );

  const difficultyOptions = useMemo<SelectOption[]>(
    () => [
      { value: "", label: t("web.issues_default_backend") },
      ...importOptions.difficulties.map((value) => ({ value, label: t(`web.diff_${value}`) })),
    ],
    [t],
  );

  const riskOptions = useMemo<SelectOption[]>(
    () => [
      { value: "", label: t("web.issues_default_backend") },
      ...importOptions.risks.map((value) => ({ value, label: t(`web.risk_${value}`) })),
    ],
    [t],
  );

  const scaleOptions = useMemo<SelectOption[]>(
    () => [
      { value: "", label: t("web.issues_default_backend") },
      ...importOptions.scales.map((value) => ({ value, label: value })),
    ],
    [t],
  );

  const formatActionError = (failure: unknown): string => {
    if (failure instanceof ApiError) {
      switch (failure.code) {
        case "launcher_not_supported":
          return t("web.issues_err_launcher");
        case "result_unavailable":
          return t("web.issues_err_result_unavailable");
        case "work_not_ready":
          return t("web.issues_err_work_not_ready");
        case "already_bound":
          return t("web.issues_err_already_bound");
        case "not_bound":
          return t("web.issues_err_not_bound");
        case "invalid_state":
          return t("web.issues_err_invalid_state");
        case "import_conflict":
          return t("web.issues_err_import_conflict");
        case "busy":
          return t("web.issues_err_busy");
      }
    }
    return errorMessage(failure);
  };

  const submit = async () => {
    setBusy(true);
    setError("");
    try {
      if (action === "import") {
        const res = await api.importIssue(project, issue.number, {
          type: cardType || undefined,
          difficulty: difficulty || undefined,
          risk: risk || undefined,
          scale: scale || undefined,
          large: sizeDecided ? false : large,
          comments,
        });
        const text = res.existing
          ? t("web.issues_imported_existing", issue.number, res.task_id)
          : t("web.issues_imported", issue.number, res.task_id);
        onDone({ text, taskId: res.task_id });
        return;
      }
      const req = {
        agent: agent.trim() || undefined,
        launcher: launcher.trim() || undefined,
      };
      if (action === "takeover") {
        const res = await api.takeoverIssue(project, issue.number, req);
        onDone({ text: t("web.issues_action_started", t("web.issues_act_takeover"), issue.number, res.agent, res.launcher) });
        return;
      }
      if (action === "refine") {
        const res = await api.refineIssue(project, issue.number, req);
        onDone({ text: t("web.issues_action_started", t("web.issues_act_refine"), issue.number, res.agent, res.launcher) });
        return;
      }
      const res = await api.resultIssue(project, issue.number, req);
      onDone({ text: t("web.issues_action_started", t("web.issues_act_result"), issue.number, res.agent, res.launcher) });
    } catch (failure) {
      setError(formatActionError(failure));
    } finally {
      setBusy(false);
    }
  };

  const title = t(`web.issues_dialog_${action}_title`, issue.number);

  return (
    <Sheet title={title} submitLabel={t(`web.issues_act_${action}`)} busy={busy} error={error} onClose={onClose} onSubmit={() => void submit()}>
      <p className="issue-dialog-subtitle">{issue.title}</p>
      {action === "import" ? (
        <div className="issue-form">
          <SelectMenu
            label={t("web.meta_type")}
            value={cardType}
            options={typeOptions}
            autoFocusTarget
            disabled={busy}
            onChange={setCardType}
          />
          <SelectMenu
            label={t("web.badge_difficulty")}
            value={difficulty}
            options={difficultyOptions}
            disabled={busy}
            onChange={setDifficulty}
          />
          <SelectMenu
            label={t("web.badge_risk")}
            value={risk}
            options={riskOptions}
            disabled={busy}
            onChange={setRisk}
          />
          <SelectMenu
            label={t("web.badge_scale")}
            value={scale}
            options={scaleOptions}
            disabled={busy}
            onChange={setScale}
          />
          {!sizeDecided && (
            <Switch
              checked={large}
              onChange={setLarge}
              label={t("web.issues_import_large")}
              disabled={busy}
            />
          )}
          <Switch
            checked={comments}
            onChange={setComments}
            label={t("web.issues_import_comments")}
            disabled={busy}
          />
        </div>
      ) : (
        <div className="issue-form">
          <p className="issue-dialog-desc">{t(`web.issues_dialog_${action}_body`)}</p>
          <AgentLauncherFields
            api={api}
            project={project}
            agent={agent}
            launcher={launcher}
            onAgentChange={setAgent}
            onLauncherChange={setLauncher}
            disabled={busy}
            autoFocusAgent
          />
        </div>
      )}
    </Sheet>
  );
}
