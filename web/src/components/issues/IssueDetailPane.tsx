import { formatTime } from "../../format";
import { taskHash } from "../../hooks/useHashRoute";
import { useI18n } from "../../i18n";
import type { IssueActionName, IssueDetailResponse } from "../../typesIssues";
import { Banner, Button, Icon, Menu, type MenuItem } from "../../ui";
import { Markdown } from "../Markdown";
import { formatBoundCardState } from "./IssueList";
import { safeExternalUrl } from "./safeUrl";

interface IssueDetailPaneProps {
  detail: IssueDetailResponse;
  cardTitlesById: ReadonlyMap<string, string>;
  onAction: (action: IssueActionName) => void;
}

export function IssueDetailPane({ detail, cardTitlesById, onAction }: IssueDetailPaneProps) {
  const { t, language } = useI18n();
  const externalUrl = safeExternalUrl(detail.url);
  const bound = detail.bound_card ?? null;
  const boundTitle = bound ? cardTitlesById.get(bound.task_id) : undefined;
  const availableActions = detail.available_actions ?? [];
  const warnings = detail.warnings ?? [];
  const labels = detail.labels ?? [];
  const assignees = detail.assignees ?? [];
  const comments = detail.comments ?? [];
  const primaryAction = availableActions[0] ?? null;
  const secondaryActions = availableActions.slice(1);
  const moreItems: MenuItem[] = secondaryActions.map((act) => ({
    id: act,
    label: t(`web.issues_act_${act}`),
    onSelect: () => onAction(act),
  }));

  return (
    <article className="issue-detail" aria-label={t("web.issues_detail_label")}>
      <header className="issue-detail-header">
        <div className="issue-detail-heading-block">
          <div className="issue-detail-meta">
            <span className={`issue-state-pill issue-state-${detail.state}`}>{t(`web.issues_state_${detail.state}`)}</span>
            <span className="issue-detail-number">#{detail.number}</span>
            {detail.author && <span className="issue-detail-muted">{t("web.issues_author", detail.author)}</span>}
            {detail.updated_at && <span className="issue-detail-muted">{formatTime(detail.updated_at, language)}</span>}
            {externalUrl && (
              <a href={externalUrl} target="_blank" rel="noopener noreferrer" className="external-link issue-external-link">
                <span>{t("web.issues_open_github")}</span>
                <Icon name="external" size={14} />
              </a>
            )}
          </div>
          <h2 className="issue-detail-title">{detail.title}</h2>
        </div>

        {(primaryAction !== null || moreItems.length > 0) && (
          <div className="issue-detail-actions" role="group" aria-label={t("actions.menu")}>
            {primaryAction !== null && (
              <Button variant="primary" size="sm" onClick={() => onAction(primaryAction)}>
                {t(`web.issues_act_${primaryAction}`)}
              </Button>
            )}
            {moreItems.length > 0 && <Menu label={t("web.more_actions")} align="end" items={moreItems} />}
          </div>
        )}
      </header>

      {detail.from_cache && <Banner tone="info">{t("web.issues_from_cache")}</Banner>}

      {warnings.length > 0 && (
        <Banner tone="warning">
          <ul className="issue-warnings-list" aria-label={t("web.warnings_title")}>
            {warnings.map((warning) => (
              <li key={warning}>{warning}</li>
            ))}
          </ul>
        </Banner>
      )}

      {bound && (
        <a href={taskHash(bound.task_id)} className="issue-bound-card">
          <span className="issue-bound-card-icon" aria-hidden="true">
            <Icon name="board" size={16} />
          </span>
          <span className="issue-bound-card-text">
            <span className="issue-bound-card-title">{boundTitle ?? bound.task_id}</span>
            <span className="issue-bound-card-sub">
              {boundTitle ? <span className="issue-bound-card-id">{bound.task_id}</span> : <span>{t("web.issues_bound_badge")}</span>}
              {bound.work_total > 0 && (
                <>
                  <span className="issue-meta-sep" aria-hidden="true">
                    ·
                  </span>
                  <span>{t("web.issues_work_progress", bound.work_done, bound.work_total)}</span>
                </>
              )}
            </span>
          </span>
          <span className="issue-bound-pill">{formatBoundCardState(bound.state, t)}</span>
          <Icon name="chevron-right" size={16} className="issue-bound-card-chevron" />
        </a>
      )}

      {(labels.length > 0 || assignees.length > 0) && (
        <div className="issue-detail-taxonomy">
          {labels.length > 0 && (
            <div className="issue-labels">
              {labels.map((label) => (
                <span key={label} className="issue-label-pill">
                  {label}
                </span>
              ))}
            </div>
          )}
          {assignees.length > 0 && (
            <p className="issue-detail-muted">{t("web.issues_assignees", assignees.join(", "))}</p>
          )}
        </div>
      )}

      <div className="issue-body">
        <Markdown html={detail.html} text={detail.body} />
      </div>

      <section className="issue-comments" aria-label={t("web.issues_comments_title", comments.length)}>
        <h3 className="issue-comments-title">{t("web.issues_comments_title", comments.length)}</h3>
        {!detail.comments_loaded && <Banner tone="info">{t("web.issues_comments_not_loaded")}</Banner>}
        {detail.comments_loaded && comments.length === 0 ? (
          <p className="issue-comments-empty">{t("web.issues_comments_empty")}</p>
        ) : comments.length > 0 ? (
          <ul className="issue-comment-list">
            {comments.map((comment, index) => {
              const commentUrl = safeExternalUrl(comment.url);
              return (
                <li key={`${comment.author}-${comment.created_at}-${index}`} className="issue-comment">
                  <div className="issue-comment-head">
                    <strong className="issue-comment-author">{comment.author}</strong>
                    {comment.created_at && <span className="issue-detail-muted">{formatTime(comment.created_at, language)}</span>}
                    {commentUrl && (
                      <a href={commentUrl} target="_blank" rel="noopener noreferrer" className="external-link issue-external-link">
                        <span>{t("web.issues_comment_link")}</span>
                        <Icon name="external" size={12} />
                      </a>
                    )}
                  </div>
                  <Markdown html={comment.html} text={comment.body} />
                </li>
              );
            })}
          </ul>
        ) : null}
      </section>
    </article>
  );
}
