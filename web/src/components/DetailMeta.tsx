import { formatTime } from "../format";
import { useI18n } from "../i18n";
import type { TaskDetail } from "../types";
import { AssessmentBadges, ExecutionLine } from "./Badges";

export function DetailMeta({ detail }: { detail: TaskDetail }) {
  const { t, language } = useI18n();
  const f = detail.flow;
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
      {f && (
        <section className="chain-info" aria-label={t("web.flow")}>
          <strong>{[f.previous, detail.task_id, f.next].filter(Boolean).join(" → ")}</strong>
          <span>{[f.role, f.status ?? t("web.not_authorized"), f.authorization, f.host, f.start?.state, f.outcome, f.finish].filter(Boolean).join(" · ")}</span>
          {f.summary && <span>{f.summary}</span>}
          {f.report_command && f.report_command !== f.action && <code>{f.report_command}</code>}
          {f.reason && <strong className="chain-line" data-attention="true">{f.reason}</strong>}
          <span>{t("web.next_action")} · <code>{f.action}</code></span>
          {detail.handoff_report && (
            <details>
              <summary>{t("web.chain_report")}</summary>
              <pre className="chain-report">{detail.handoff_report}</pre>
            </details>
          )}
        </section>
      )}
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
