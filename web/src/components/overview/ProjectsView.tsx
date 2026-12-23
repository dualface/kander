import { useId, useMemo, useRef } from "react";
import { parseTimestamp } from "../../format";
import { useOverviewFocusPreserve } from "../../hooks/useOverviewFocusPreserve";
import { useI18n } from "../../i18n";
import type { OverviewProject, OverviewResponse } from "../../types";
import { Banner, Button, EmptyState, Icon } from "../../ui";
import { cardStatus } from "../cardStatus";
import { ProjectBadge } from "./ProjectBadge";
import { sortOverviewProjects } from "./model";

export interface ProjectsViewProps {
  data: OverviewResponse | null;
  loading: boolean;
  error: string;
  onRetry: () => void;
  onOpenProject: (project: OverviewProject) => void;
  onOpenInflight: () => void;
}

export function ProjectsView({ data, loading, error, onRetry, onOpenProject, onOpenInflight }: ProjectsViewProps) {
  const { t, language } = useI18n();
  const idPrefix = useId();
  const pageRef = useRef<HTMLDivElement>(null);
  const now = useMemo(() => parseTimestamp(data?.observed_at) ?? new Date(), [data]);
  const projects = useMemo(() => sortOverviewProjects(data?.projects ?? []), [data?.projects]);
  const focusHandlers = useOverviewFocusPreserve(pageRef, [data, error]);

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
        <div className="projects-grid" aria-label={t("web.loading")}>
          {[0, 1, 2].map((index) => (
            <div key={index} className="project-card project-card-skeleton" aria-hidden="true">
              <span className="skeleton-bar skeleton-line-md" />
              <div className="project-card-metrics">
                <div className="project-card-metric">
                  <span className="skeleton-bar skeleton-line-sm" />
                  <span className="skeleton-bar skeleton-line-lg" />
                </div>
                <div className="project-card-metric">
                  <span className="skeleton-bar skeleton-line-sm" />
                  <span className="skeleton-bar skeleton-line-lg" />
                </div>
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

          {projects.length === 0 ? (
            <EmptyState icon="grid" title={t("web.overview_projects_empty")} />
          ) : (
            <div className="projects-grid">
              {projects.map((project) => {
                if (project.error) {
                  return (
                    <article key={project.id} className="project-card project-card-error">
                      <div className="project-card-header">
                        <h2 className="project-card-name">{project.name}</h2>
                        <ProjectBadge isLocal={project.is_local_cwd} />
                      </div>
                      <div className="project-card-failure" role="alert">
                        <Icon name="error" size={15} className="project-card-failure-icon" />
                        <span className="project-card-failure-text">{t("web.overview_project_error", project.error)}</span>
                      </div>
                      <div className="project-card-actions">
                        <Button variant="secondary" size="sm" onClick={onRetry}>
                          {t("web.retry")}
                        </Button>
                      </div>
                    </article>
                  );
                }

                const counts = project.counts ?? { backlog: 0, todo: 0, working: 0, review: 0 };
                const unstarted = counts.backlog + counts.todo;
                const inflight = counts.working + counts.review;
                let attentionCount = 0;
                for (const card of project.inflight ?? []) {
                  if (cardStatus(card, now, language)?.needsAttention) {
                    attentionCount += 1;
                  }
                }
                const metricsId = `${idPrefix}-metrics-${project.id}`;

                return (
                  <article key={project.id} className="project-card project-card-interactive">
                    <div className="project-card-header">
                      <h2 className="project-card-name">
                        <button
                          type="button"
                          className="project-card-primary"
                          aria-label={t("web.overview_open_project_board", project.name)}
                          aria-describedby={metricsId}
                          onClick={() => onOpenProject(project)}
                        >
                          {project.name}
                        </button>
                      </h2>
                      <ProjectBadge isLocal={project.is_local_cwd} />
                    </div>

                    <dl id={metricsId} className="project-card-metrics">
                      <div className="project-card-metric">
                        <dt className="project-card-metric-label">{t("web.overview_unstarted_label")}</dt>
                        <dd className="project-card-metric-value">{unstarted}</dd>
                        <dd className="project-card-metric-breakdown">
                          {t("web.overview_unstarted_breakdown", counts.backlog, counts.todo)}
                        </dd>
                      </div>
                      <div className="project-card-metric">
                        <dt className="project-card-metric-label">{t("web.overview_inflight_label")}</dt>
                        <dd className="project-card-metric-value">{inflight}</dd>
                        <dd className="project-card-metric-breakdown">
                          {t("web.overview_inflight_breakdown", counts.working, counts.review)}
                        </dd>
                      </div>
                    </dl>

                    {attentionCount > 0 && (
                      <button type="button" className="project-card-attention" onClick={onOpenInflight}>
                        <Icon name="warning" size={14} className="project-card-attention-icon" />
                        <span className="project-card-attention-label">{t("web.overview_project_attention", attentionCount)}</span>
                        <span className="visually-hidden"> — {project.name}</span>
                        <Icon name="chevron-right" size={14} className="project-card-attention-chevron" />
                      </button>
                    )}
                  </article>
                );
              })}
            </div>
          )}
        </>
      )}
    </div>
  );
}
