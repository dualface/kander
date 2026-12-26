import type { ApiClient } from "../api";
import { formatTime } from "../format";
import { useTimeline } from "../hooks/useTimeline";
import { useI18n } from "../i18n";
import { Button, Spinner } from "../ui";

const EVENT_LABEL_KEYS: Record<string, string> = {
  "project.registered": "web.ev_project_registered",
  "project.rebound": "web.ev_project_rebound",
  "project.renamed": "web.ev_project_renamed",
  "project.policy_updated": "web.ev_project_policy_updated",
  "project.imported": "web.ev_project_imported",
  "task.created": "web.ev_task_created",
  "task.moved": "web.ev_task_moved",
  "task.confirmed": "web.ev_task_confirmed",
  "task.document_updated": "web.ev_task_document_updated",
  "task.assigned": "web.ev_task_assigned",
  "task.decision_recorded": "web.ev_task_decision_recorded",
  "task.decision_mode_changed": "web.ev_task_decision_mode_changed",
  "claim.acquired": "web.ev_claim_acquired",
  "claim.taken_over": "web.ev_claim_taken_over",
  "claim.confirmed": "web.ev_claim_confirmed",
  "claim.released": "web.ev_claim_released",
  "claim.updated": "web.ev_claim_updated",
  "claim.observation_changed": "web.ev_claim_observation_changed",
  "request.created": "web.ev_request_created",
  "request.answered": "web.ev_request_answered",
  "request.superseded": "web.ev_request_superseded",
  "delivery.recorded": "web.ev_delivery_recorded",
  "review.plan_updated": "web.ev_review_plan_updated",
  "review.run_changed": "web.ev_review_run_changed",
  "review.finding_updated": "web.ev_review_finding_updated",
  "review.closed": "web.ev_review_closed",
  "integration.changed": "web.ev_integration_changed",
  "integration.confirmed": "web.ev_integration_confirmed",
  "issue.result_saved": "web.ev_issue_result_saved",
  "residual.recorded": "web.ev_residual_recorded",
  "residual.triaged": "web.ev_residual_triaged",
  "residual.accepted": "web.ev_residual_accepted",
  "host.online": "web.ev_host_online",
  "host.offline": "web.ev_host_offline",
  "start_order.created": "web.ev_start_order_created",
  "start_order.changed": "web.ev_start_order_changed",
  "handoff.finish_changed": "web.ev_handoff_finish_changed",
  "handoff.recorded": "web.ev_handoff_recorded",
  "handoff.stop_write_confirmed": "web.ev_handoff_stop_write_confirmed",
  "handoff.intent_changed": "web.ev_handoff_intent_changed",
  "start_authorization.scheduled_start_changed": "web.ev_start_authorization_scheduled_start_changed",
  "start_authorization.created": "web.ev_start_authorization_created",
  "start_authorization.revoked": "web.ev_start_authorization_revoked",
};

const KNOWN_STATES = new Set(["backlog", "todo", "working", "handed_off", "review", "done", "archived", "trash"]);

export function eventLabel(type: string, t: (key: string) => string): string {
  const key = EVENT_LABEL_KEYS[type];
  return key ? t(key) : type;
}

interface TimelineProps {
  api: ApiClient;
  project: string;
  taskId: string;
  tick: number;
  enabled: boolean;
}

export function Timeline({ api, project, taskId, tick, enabled }: TimelineProps) {
  const { t, language } = useI18n();
  const timeline = useTimeline(api, project, taskId, enabled, tick);
  if (!enabled) {
    return <p className="muted">{t("web.activity_unavailable")}</p>;
  }
  if (timeline.loading && timeline.events.length === 0) {
    return <Spinner size="page" label={t("web.activity_loading")} />;
  }
  return (
    <div className="timeline-wrap">
      {timeline.error !== "" && (
        <p className="inline-error" role="alert">
          {t("web.activity_error", timeline.error)}
        </p>
      )}
      {timeline.events.length === 0 && timeline.error === "" && <p className="muted">{t("web.activity_empty")}</p>}
      {timeline.events.length > 0 && (
        <ol className="timeline">
          {timeline.events.map((event) => (
            <li key={event.seq} className="timeline-item">
              <div className="timeline-row-main">
                <span className="timeline-title">{eventLabel(event.type, t)}</span>
                {event.state && (
                  <span className="badge">{KNOWN_STATES.has(event.state) ? t(`web.col_${event.state}`) : event.state}</span>
                )}
              </div>
              <div className="timeline-row-meta">
                {event.actor && <span className="timeline-actor">{event.actor}</span>}
                {event.revision !== undefined && <span className="timeline-rev">r{event.revision}</span>}
                {event.at && <time dateTime={event.at}>{formatTime(event.at, language)}</time>}
              </div>
            </li>
          ))}
        </ol>
      )}
      {timeline.hasMore && (
        <Button variant="secondary" size="sm" onClick={timeline.loadMore} busy={timeline.loadingMore}>
          {timeline.loadingMore ? t("web.activity_loading") : t("web.activity_load_older")}
        </Button>
      )}
    </div>
  );
}
