import { useId, useMemo, useRef } from "react";
import { parseTimestamp } from "../../format";
import { useOverviewFocusPreserve } from "../../hooks/useOverviewFocusPreserve";
import { useI18n } from "../../i18n";
import type { OverviewProject, OverviewResponse } from "../../types";
import { Banner, Button, EmptyState, GroupedList, Icon, ListRow } from "../../ui";
import { AgentAvatar } from "../Badges";
import { cardExecutor, cardStatus, formatCardStatus } from "../cardStatus";
import { ProjectBadge } from "./ProjectBadge";
import { sortInflightCards, sortOverviewProjects } from "./model";

export interface InflightViewProps {
  data: OverviewResponse | null;
  loading: boolean;
  error: string;
  onRetry: () => void;
  onOpenProject: (project: OverviewProject) => void;
  onOpenTask: (project: OverviewProject, taskId: string) => void;
}

export function InflightView({ data, loading, error, onRetry, onOpenProject, onOpenTask }: InflightViewProps) {
  const { t, language } = useI18n();
  const idPrefix = useId();
  const pageRef = useRef<HTMLDivElement>(null);
  const now = useMemo(() => parseTimestamp(data?.observed_at) ?? new Date(), [data]);
  const sortedProjects = useMemo(() => sortOverviewProjects(data?.projects ?? []), [data?.projects]);
  const focusHandlers = useOverviewFocusPreserve(pageRef, [data, error]);

  const { activeGroups, failedProjects } = useMemo(() => {
    const groups: Array<{ project: OverviewProject; tasks: ReturnType<typeof sortInflightCards> }> = [];
    const failed: OverviewProject[] = [];
    for (const project of sortedProjects) {
      if (project.error) {
        failed.push(project);
        continue;
      }
      const tasks = sortInflightCards(project.inflight ?? []);
      if (tasks.length > 0) {
        groups.push({ project, tasks });
      }
    }
    return { activeGroups: groups, failedProjects: failed };
  }, [sortedProjects]);

  return (
    <div ref={pageRef} className="overview-page" tabIndex={-1} aria-busy={loading} {...focusHandlers}>
      {data === null && error !== "" && (
        <div className="state-box" role="alert">
          <p>{t("web.overview_error", error)}</p>
          <Button variant="secondary" onClick={onRetry}>
            {t("web.retry")}
          </Button>
        </div>
      )}

      {data === null && error === "" && (
        <div className="inflight-groups" aria-label={t("web.loading")}>
          {[0, 1].map((index) => (
            <div key={index} className="inflight-skeleton-group" aria-hidden="true">
              <span className="skeleton-bar skeleton-col-title" />
              <div className="inflight-skeleton-list">
                <span className="skeleton-bar skeleton-line-lg" />
                <span className="skeleton-bar skeleton-line-md" />
              </div>
            </div>
          ))}
        </div>
      )}

      {data !== null && (
        <>
          {error !== "" && (
            <Banner
              tone="error"
              className="overview-refresh-banner"
              action={
                <Button variant="secondary" size="sm" onClick={onRetry}>
                  {t("web.retry")}
                </Button>
              }
            >
              {t("web.overview_error", error)}
            </Banner>
          )}

          {activeGroups.length === 0 && failedProjects.length === 0 && (
            <EmptyState icon="check" title={t("web.overview_inflight_empty")} />
          )}

          {activeGroups.length > 0 && (
            <div className="inflight-groups">
              {activeGroups.map(({ project, tasks }) => {
                const headingId = `${idPrefix}-group-${project.id}`;
                return (
                  <section key={project.id} className="inflight-group" aria-labelledby={headingId}>
                    <h2 id={headingId} className="inflight-group-heading">
                      <button
                        type="button"
                        className="inflight-project-link"
                        aria-label={t("web.overview_open_project_board", project.name)}
                        onClick={() => onOpenProject(project)}
                      >
                        <span className="inflight-project-name">{project.name}</span>
                        <ProjectBadge isLocal={project.is_local_cwd} />
                        <span className="inflight-project-count">{tasks.length}</span>
                        <Icon name="chevron-right" size={14} className="inflight-project-chevron" />
                      </button>
                    </h2>

                    <GroupedList className="inflight-group-list" ariaLabel={project.name}>
                      {tasks.map((card) => {
                        const status = cardStatus(card, now, language);
                        const exec = cardExecutor(card);
                        const execText = exec ? [exec.agent, exec.host].filter(Boolean).join(" · ") : "";
                        const needsAttention = Boolean(status?.needsAttention);
                        const statusClass =
                          status?.tone === "attention"
                            ? "inflight-task-status inflight-task-status-attention"
                            : status?.tone === "running"
                              ? "inflight-task-status inflight-task-status-running"
                              : "inflight-task-status";

                        return (
                          <ListRow
                            key={card.task_id}
                            className={needsAttention ? "inflight-task-row inflight-task-row-attention" : "inflight-task-row"}
                            leading={<AgentAvatar agent={exec?.agent ?? ""} size="md" />}
                            title={
                              <span className="inflight-task-title-line">
                                <span className="inflight-task-title">{card.title}</span>
                                <span className="badge inflight-state-badge">{t(`web.col_${card.state}`)}</span>
                              </span>
                            }
                            subtitle={
                              status ? (
                                <span className={statusClass}>
                                  <Icon
                                    name={status.icon}
                                    size={14}
                                    spin={status.tone === "running"}
                                    className="inflight-task-status-icon"
                                  />
                                  <span>{formatCardStatus(status, t)}</span>
                                </span>
                              ) : undefined
                            }
                            value={execText !== "" ? <span className="inflight-task-exec">{execText}</span> : undefined}
                            chevron
                            onClick={() => onOpenTask(project, card.task_id)}
                          />
                        );
                      })}
                    </GroupedList>
                  </section>
                );
              })}
            </div>
          )}

          {failedProjects.length > 0 && (
            <Banner
              tone="warning"
              className="inflight-failed-notice"
              action={
                <Button variant="secondary" size="sm" onClick={onRetry}>
                  {t("web.retry")}
                </Button>
              }
            >
              {t("web.overview_failed_projects_notice", failedProjects.map((project) => project.name).join(", "))}
            </Banner>
          )}
        </>
      )}
    </div>
  );
}
