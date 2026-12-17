import { useTimeline } from "../hooks/useTimeline";
import { formatTime } from "../format";
import { useI18n } from "../i18n";
import type { ApiClient } from "../api";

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
    return <p className="muted">{t("web.activity_loading")}</p>;
  }
  return (
    <div className="timeline-wrap">
      {timeline.error !== "" && (
        <p className="inline-error" role="alert">
          {t("web.activity_error", timeline.error)}
        </p>
      )}
      {timeline.events.length === 0 && timeline.error === "" && <p className="muted">{t("web.activity_empty")}</p>}
      <ol className="timeline">
        {timeline.events.map((event) => (
          <li key={event.seq} className="timeline-item">
            <span className="timeline-type">{event.type}</span>
            {event.state && <span className="badge">{event.state}</span>}
            {event.revision !== undefined && <span className="timeline-rev">r{event.revision}</span>}
            {event.actor && <span className="timeline-actor">{event.actor}</span>}
            {event.at && <time dateTime={event.at}>{formatTime(event.at, language)}</time>}
          </li>
        ))}
      </ol>
      {timeline.hasMore && (
        <button type="button" className="button" onClick={timeline.loadMore} disabled={timeline.loadingMore}>
          {timeline.loadingMore ? t("web.activity_loading") : t("web.activity_load_older")}
        </button>
      )}
    </div>
  );
}
