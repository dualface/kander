import { formatTime } from "../../format";
import { taskHash } from "../../hooks/useHashRoute";
import { useI18n } from "../../i18n";
import type { IssueActionName, IssueDetailResponse } from "../../typesM3";
import { Markdown } from "../Markdown";
import { safeExternalUrl } from "./safeUrl";

interface IssueDetailPaneProps {
  detail: IssueDetailResponse;
  onAction: (action: IssueActionName) => void;
}

export function IssueDetailPane({ detail, onAction }: IssueDetailPaneProps) {
  const { t, language } = useI18n();
  const externalUrl = safeExternalUrl(detail.url);
  const bound = detail.bound_card ?? null;

  return (
    <article className="panel-card issue-detail" aria-label={t("web.issues_detail_label")}>
      <div className="panel-head">
        <div>
          <h2 className="panel-title">
            #{detail.number} {detail.title}
          </h2>
          <div className="issue-meta">
            <span className={`badge issue-state-${detail.state}`}>{t(`web.issues_state_${detail.state}`)}</span>
            {detail.author && <span className="muted">{t("web.issues_author", detail.author)}</span>}
            {detail.updated_at && <span className="muted">{formatTime(detail.updated_at, language)}</span>}
            {externalUrl && (
              <a href={externalUrl} target="_blank" rel="noopener noreferrer" className="external-link">
                {t("web.issues_open_github")}
              </a>
            )}
          </div>
        </div>
        {detail.available_actions.length > 0 && (
          <div className="actions" role="group" aria-label={t("actions.menu")}>
            {detail.available_actions.map((action, index) => (
              <button key={action} type="button" className={index === 0 ? "button button-primary" : "button"} onClick={() => onAction(action)}>
                {t(`web.issues_act_${action}`)}
              </button>
            ))}
          </div>
        )}
      </div>

      {detail.from_cache && (
        <div className="banner banner-info" role="status">
          {t("web.issues_from_cache")}
        </div>
      )}

      {detail.warnings && detail.warnings.length > 0 && (
        <ul className="warnings" aria-label={t("web.warnings_title")}>
          {detail.warnings.map((warning) => (
            <li key={warning}>{warning}</li>
          ))}
        </ul>
      )}

      {bound && (
        <div className="bound-card-bar">
          <span className="badge badge-type">{t("web.issues_bound_badge")}</span>
          <a href={taskHash(bound.task_id)} className="bound-card-link">
            {bound.task_id}
          </a>
          <span className="badge">{bound.state}</span>
          {bound.work_total > 0 && (
            <span className="muted">
              {t("web.issues_work_progress", bound.work_done, bound.work_total)}
            </span>
          )}
        </div>
      )}

      {detail.labels.length > 0 && (
        <div className="issue-labels">
          {detail.labels.map((label) => (
            <span key={label} className="badge">
              {label}
            </span>
          ))}
        </div>
      )}

      {detail.assignees.length > 0 && (
        <p className="muted">
          {t("web.issues_assignees", detail.assignees.join(", "))}
        </p>
      )}

      <div className="issue-body">
        <Markdown html={detail.html} text={detail.body} />
      </div>

      <section className="issue-comments" aria-label={t("web.issues_comments_title", detail.comments.length)}>
        <h3 className="subsection-title">{t("web.issues_comments_title", detail.comments.length)}</h3>
        {detail.comments.length === 0 ? (
          <p className="muted">{t("web.issues_comments_empty")}</p>
        ) : (
          <ul className="issue-comment-list">
            {detail.comments.map((comment, index) => {
              const commentUrl = safeExternalUrl(comment.url);
              return (
                <li key={`${comment.author}-${comment.created_at}-${index}`} className="issue-comment">
                  <div className="issue-comment-head">
                    <strong>{comment.author}</strong>
                    {comment.created_at && <span className="muted">{formatTime(comment.created_at, language)}</span>}
                    {commentUrl && (
                      <a href={commentUrl} target="_blank" rel="noopener noreferrer" className="external-link">
                        {t("web.issues_comment_link")}
                      </a>
                    )}
                  </div>
                  <Markdown html={comment.html} text={comment.body} />
                </li>
              );
            })}
          </ul>
        )}
      </section>
    </article>
  );
}
