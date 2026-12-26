import { formatTime } from "../format";
import { useI18n } from "../i18n";
import type { TaskDetail, TaskFlow } from "../types";
import { Disclosure, GroupedList, ListRow } from "../ui";
import { cardExecutor } from "./cardStatus";

const DIFFICULTY_KEYS: Record<string, string> = {
  routine: "web.diff_routine",
  standard: "web.diff_standard",
  hard: "web.diff_hard",
  frontier: "web.diff_frontier",
};

const RISK_KEYS: Record<string, string> = {
  low: "web.risk_low",
  medium: "web.risk_medium",
  high: "web.risk_high",
  critical: "web.risk_critical",
};

const RESULT_KEYS: Record<string, string> = {
  completed: "web.result_completed",
  cancelled: "web.result_cancelled",
  duplicate: "web.result_duplicate",
  wontfix: "web.result_wontfix",
  trashed: "web.result_trashed",
};

const FLOW_ROLE_KEYS: Record<string, string> = {
  standalone: "web.flow_role_standalone",
  head: "web.flow_role_head",
  stage: "web.flow_role_stage",
  tail: "web.flow_role_tail",
};

function hasHandoffDetails(detail: TaskDetail): boolean {
  if (detail.handoff_report) {
    return true;
  }
  const f = detail.flow;
  if (!f) {
    return false;
  }
  return Boolean(
    (f.role && f.role !== "standalone") ||
      (f.members && f.members.length > 0) ||
      f.previous ||
      f.next ||
      f.tail ||
      f.summary ||
      (f.report_command && f.report_command !== f.action),
  );
}

function formatExecutor(detail: TaskDetail): string {
  const exec = cardExecutor(detail);
  if (exec !== null) {
    return [exec.agent, exec.host].filter(Boolean).join(" · ");
  }
  return detail.owner ?? "";
}

function formatFlowRole(role: string | undefined, t: (key: string) => string): string {
  if (!role) {
    return "";
  }
  const key = FLOW_ROLE_KEYS[role];
  return key ? t(key) : role;
}

function HandoffSection({
  flow,
  report,
  taskId,
  onOpenTask,
}: {
  flow?: TaskFlow;
  report?: string;
  taskId: string;
  onOpenTask: (id: string) => void;
}) {
  const { t } = useI18n();
  const roleLabel = formatFlowRole(flow?.role, t);
  const statusSummary = [
    roleLabel,
    flow ? (flow.status ?? t("web.not_authorized")) : "",
    flow?.host,
    flow?.outcome,
    flow?.finish,
  ]
    .filter(Boolean)
    .join(" · ");

  return (
    <div className="detail-handoff">
      <GroupedList title={t("web.detail_handoff_title")} className="detail-grouped-list">
        {flow?.previous && (
          <ListRow
            title={t("web.detail_handoff_prev")}
            value={<span className="detail-mono-value">{flow.previous}</span>}
            chevron
            onClick={() => onOpenTask(flow.previous!)}
          />
        )}
        {flow?.next && (
          <ListRow
            title={t("web.detail_handoff_next")}
            value={<span className="detail-mono-value">{flow.next}</span>}
            chevron
            onClick={() => onOpenTask(flow.next!)}
          />
        )}
        {flow?.tail && flow.tail !== flow.next && flow.tail !== taskId && (
          <ListRow
            title={t("web.detail_handoff_tail")}
            value={<span className="detail-mono-value">{flow.tail}</span>}
            chevron
            onClick={() => onOpenTask(flow.tail!)}
          />
        )}
        {flow?.members && flow.members.length > 0 && (
          <ListRow
            title={t("web.detail_handoff_members")}
            subtitle={
              <span className="detail-handoff-members">
                {flow.members.map((memberId, index) => (
                  <span key={memberId} className="detail-handoff-member-item">
                    {index > 0 && <span aria-hidden="true"> → </span>}
                    {memberId === taskId ? (
                      <strong className="detail-mono-value">{memberId}</strong>
                    ) : (
                      <button
                        type="button"
                        className="detail-handoff-member-link"
                        onClick={() => onOpenTask(memberId)}
                      >
                        {memberId}
                      </button>
                    )}
                  </span>
                ))}
              </span>
            }
          />
        )}
        {flow?.authorization && (
          <ListRow
            title={t("web.detail_handoff_auth")}
            value={<code className="detail-mono-value">{flow.authorization}</code>}
          />
        )}
        {flow?.summary && <ListRow title={t("web.detail_handoff_summary")} subtitle={flow.summary} />}
        {statusSummary !== "" && <ListRow title={t("web.flow")} subtitle={statusSummary} />}
        {flow?.reason && (
          <ListRow
            title={t("web.detail_handoff_reason")}
            subtitle={<span className="detail-handoff-reason">{flow.reason}</span>}
          />
        )}
        {flow?.report_command && flow.report_command !== flow.action && (
          <ListRow title={t("web.detail_handoff_report_cmd")} subtitle={<code>{flow.report_command}</code>} />
        )}
      </GroupedList>
      {report && (
        <Disclosure title={t("web.chain_report")} defaultOpen={false} className="detail-section-disclosure">
          <pre className="chain-report">{report}</pre>
        </Disclosure>
      )}
    </div>
  );
}

export function DetailMeta({ detail, onOpenTask }: { detail: TaskDetail; onOpenTask: (id: string) => void }) {
  const { t, language } = useI18n();

  const diffValue = detail.difficulty ? (DIFFICULTY_KEYS[detail.difficulty] ? t(DIFFICULTY_KEYS[detail.difficulty]) : detail.difficulty) : "";
  const riskValue = detail.risk ? (RISK_KEYS[detail.risk] ? t(RISK_KEYS[detail.risk]) : detail.risk) : "";
  const resultValue = detail.result ? (RESULT_KEYS[detail.result] ? t(RESULT_KEYS[detail.result]) : detail.result) : "";

  const rows: Array<[string, string]> = [
    ["web.meta_type", detail.type ?? ""],
    ["web.badge_difficulty", diffValue],
    ["web.badge_risk", riskValue],
    ["web.badge_scale", detail.scale ?? ""],
    ["web.meta_submitter", detail.submitter ?? ""],
    ["web.meta_assignee", detail.assignee ?? ""],
    ["web.meta_executor", formatExecutor(detail)],
    ["web.meta_created", formatTime(detail.created_at, language)],
    ["web.meta_started", formatTime(detail.started_at, language)],
    ["web.meta_completed", formatTime(detail.completed_at, language)],
    ["web.meta_result", resultValue],
  ];
  const visibleRows = rows.filter(([, value]) => value !== "");
  const showHandoff = hasHandoffDetails(detail);

  if (!showHandoff && visibleRows.length === 0) {
    return null;
  }

  return (
    <div className="detail-meta">
      {showHandoff && (
        <HandoffSection
          flow={detail.flow}
          report={detail.handoff_report}
          taskId={detail.task_id}
          onOpenTask={onOpenTask}
        />
      )}
      {visibleRows.length > 0 && (
        <GroupedList title={t("web.detail_info_title")} className="detail-grouped-list">
          {visibleRows.map(([key, value]) => (
            <ListRow key={key} title={t(key)} value={value} />
          ))}
        </GroupedList>
      )}
    </div>
  );
}
