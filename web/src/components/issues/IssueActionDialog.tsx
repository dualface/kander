import { useState } from "react";
import { ApiError, errorMessage, type ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { IssueActionName, IssueDetailResponse } from "../../typesM3";
import { Dialog } from "../Dialog";

interface IssueActionDialogProps {
  api: ApiClient;
  project: string;
  issue: IssueDetailResponse;
  action: IssueActionName;
  onClose: () => void;
  onDone: (message: string) => void;
}

const TYPES = ["", "Feature", "Bug", "Chore", "Refactor", "Docs", "Test"];
const DIFFICULTIES = ["", "trivial", "normal", "hard", "frontier"];
const RISKS = ["", "low", "medium", "high", "critical"];
const SCALES = ["", "XS", "S", "M", "L"];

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
          large,
          comments,
        });
        onDone(t("web.issues_imported", issue.number, res.task_id));
        return;
      }
      const req = {
        agent: agent.trim() || undefined,
        launcher: launcher.trim() || undefined,
      };
      if (action === "takeover") {
        const res = await api.takeoverIssue(project, issue.number, req);
        onDone(t("web.issues_action_started", t("web.issues_act_takeover"), issue.number, res.agent, res.launcher));
        return;
      }
      if (action === "refine") {
        const res = await api.refineIssue(project, issue.number, req);
        onDone(t("web.issues_action_started", t("web.issues_act_refine"), issue.number, res.agent, res.launcher));
        return;
      }
      const res = await api.resultIssue(project, issue.number, req);
      onDone(t("web.issues_action_started", t("web.issues_act_result"), issue.number, res.agent, res.launcher));
    } catch (failure) {
      setError(formatActionError(failure));
    } finally {
      setBusy(false);
    }
  };

  const title = t(`web.issues_dialog_${action}_title`, issue.number);

  return (
    <Dialog title={title} submitLabel={t(`web.issues_act_${action}`)} busy={busy} error={error} onClose={onClose} onSubmit={() => void submit()}>
      <p className="muted">{issue.title}</p>
      {action === "import" ? (
        <div className="issue-form">
          <label className="form-field">
            <span>{t("web.meta_type")}</span>
            <select value={cardType} onChange={(event) => setCardType(event.target.value)} data-autofocus>
              {TYPES.map((value) => (
                <option key={value || "default"} value={value}>
                  {value || t("web.issues_default_option")}
                </option>
              ))}
            </select>
          </label>
          <label className="form-field">
            <span>{t("web.badge_difficulty")}</span>
            <select value={difficulty} onChange={(event) => setDifficulty(event.target.value)}>
              {DIFFICULTIES.map((value) => (
                <option key={value || "default"} value={value}>
                  {value || t("web.issues_default_option")}
                </option>
              ))}
            </select>
          </label>
          <label className="form-field">
            <span>{t("web.badge_risk")}</span>
            <select value={risk} onChange={(event) => setRisk(event.target.value)}>
              {RISKS.map((value) => (
                <option key={value || "default"} value={value}>
                  {value || t("web.issues_default_option")}
                </option>
              ))}
            </select>
          </label>
          <label className="form-field">
            <span>{t("web.badge_scale")}</span>
            <select value={scale} onChange={(event) => setScale(event.target.value)}>
              {SCALES.map((value) => (
                <option key={value || "default"} value={value}>
                  {value || t("web.issues_default_option")}
                </option>
              ))}
            </select>
          </label>
          <label className="toggle">
            <input type="checkbox" checked={large} onChange={(event) => setLarge(event.target.checked)} />
            <span>{t("web.issues_import_large")}</span>
          </label>
          <label className="toggle">
            <input type="checkbox" checked={comments} onChange={(event) => setComments(event.target.checked)} />
            <span>{t("web.issues_import_comments")}</span>
          </label>
        </div>
      ) : (
        <div className="issue-form">
          <p>{t(`web.issues_dialog_${action}_body`)}</p>
          <label className="form-field">
            <span>{t("web.field_agent")}</span>
            <input type="text" value={agent} placeholder={t("web.issues_default_option")} onChange={(event) => setAgent(event.target.value)} data-autofocus />
          </label>
          <label className="form-field">
            <span>{t("web.field_launcher")}</span>
            <input type="text" value={launcher} placeholder={t("web.issues_default_option")} onChange={(event) => setLauncher(event.target.value)} />
          </label>
        </div>
      )}
    </Dialog>
  );
}
