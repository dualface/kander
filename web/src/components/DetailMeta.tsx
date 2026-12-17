import { formatTime } from "../format";
import { useI18n } from "../i18n";
import type { TaskDetail } from "../types";
import { AssessmentBadges, ExecutionLine } from "./Badges";

export function DetailMeta({ detail }: { detail: TaskDetail }) {
  const { t, language } = useI18n();
  const rows: [string, string][] = [
    ["web.meta_state", t(`web.col_${detail.state}`)],
    ["web.meta_type", detail.type ?? ""],
    ["web.meta_kind", detail.kind ?? ""],
    ["web.meta_owner", detail.owner ?? ""],
    ["web.meta_assignee", detail.assignee ?? ""],
    ["web.meta_submitter", detail.submitter ?? ""],
    ["web.meta_group", detail.task_group ?? ""],
    ["web.meta_decision_mode", detail.decision_mode ?? ""],
    ["web.meta_result", detail.result ?? ""],
    ["web.meta_created", formatTime(detail.created_at, language)],
    ["web.meta_started", formatTime(detail.started_at, language)],
    ["web.meta_completed", formatTime(detail.completed_at, language)],
    ["web.meta_revision", String(detail.revision)],
  ];
  return (
    <div className="detail-meta">
      <div className="detail-badges">
        <AssessmentBadges card={detail} />
        <ExecutionLine card={detail} />
      </div>
      <dl className="kv kv-grid">
        {rows
          .filter(([, value]) => value !== "")
          .map(([key, value]) => (
            <div key={key} className="kv-row">
              <dt>{t(key)}</dt>
              <dd>{value}</dd>
            </div>
          ))}
      </dl>
    </div>
  );
}
