import type { ApiClient } from "../api";
import { useI18n } from "../i18n";
import type { ActionName, TaskDetail } from "../types";
import { ActionBar } from "./ActionBar";
import { DetailMeta } from "./DetailMeta";
import { DetailTabs } from "./DetailTabs";

interface TaskDetailPanelProps {
  api: ApiClient;
  project: string;
  taskId: string;
  detail: TaskDetail | null;
  loading: boolean;
  error: string;
  tick: number;
  capabilities: Record<string, boolean>;
  busyAction: ActionName | null;
  readOnly?: boolean;
  focusActionsTick?: number;
  onAction: (action: ActionName) => void;
  onRetry: () => void;
  onClose: () => void;
}

export function TaskDetailPanel(props: TaskDetailPanelProps) {
  const { t } = useI18n();
  const { detail } = props;
  return (
    <aside className="detail" aria-label={t("web.detail_label")} aria-busy={props.loading}>
      <div className="detail-head">
        <div className="detail-heading">
          <h2 className="detail-title">{detail ? detail.title : props.taskId}</h2>
          <span className="card-id">{props.taskId}</span>
        </div>
        <button type="button" className="button" onClick={props.onClose}>
          {t("web.close")}
        </button>
      </div>
      {props.error !== "" && (
        <div className="state-box" role="alert">
          <p>{t("web.detail_error", props.error)}</p>
          <button type="button" className="button" onClick={props.onRetry}>
            {t("web.retry")}
          </button>
        </div>
      )}
      {detail === null && props.error === "" && <p className="muted state-box">{t("web.detail_loading")}</p>}
      {detail && (
        <div className="detail-body">
          {detail.warnings && detail.warnings.length > 0 && (
            <ul className="warnings" aria-label={t("web.warnings_title")}>
              {detail.warnings.map((warning) => (
                <li key={warning}>{warning}</li>
              ))}
            </ul>
          )}
          <ActionBar detail={detail} capabilities={props.capabilities} busy={props.busyAction} readOnly={props.readOnly} focusTick={props.focusActionsTick} onAction={props.onAction} />
          <DetailMeta detail={detail} />
          <DetailTabs key={detail.task_id} api={props.api} project={props.project} detail={detail} tick={props.tick} historyEnabled={props.capabilities.history !== false} />
        </div>
      )}
    </aside>
  );
}
