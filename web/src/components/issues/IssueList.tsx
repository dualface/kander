import { formatRelativeTime } from "../../format";
import { useI18n } from "../../i18n";
import type { IssueListItem } from "../../typesIssues";
import { Banner, Button, EmptyState, Icon } from "../../ui";

const KNOWN_COLUMN_STATES = new Set(["backlog", "todo", "working", "handed_off", "review", "done", "archived", "trash"]);
const SKELETON_ROWS = [0, 1, 2, 3, 4];

export function formatBoundCardState(state: string, t: (key: string) => string): string {
  return KNOWN_COLUMN_STATES.has(state) ? t(`web.col_${state}`) : state;
}

export interface IssueListProps {
  issues: readonly IssueListItem[];
  selectedNumber: number | null;
  loading: boolean;
  slowLoading: boolean;
  hasData: boolean;
  hasFilters: boolean;
  now: Date;
  onSelect: (number: number) => void;
  onClearFilters?: () => void;
}

export function IssueList({
  issues,
  selectedNumber,
  loading,
  slowLoading,
  hasData,
  hasFilters,
  now,
  onSelect,
  onClearFilters,
}: IssueListProps) {
  const { t, language } = useI18n();

  if (loading && !hasData) {
    return (
      <div className="issues-list-skeleton-wrap">
        <p className="visually-hidden" role="status" aria-live="polite">
          {slowLoading ? t("web.issues_waiting_gh") : t("web.loading")}
        </p>
        {slowLoading && (
          <Banner tone="info" icon="clock">
            {t("web.issues_waiting_gh")}
          </Banner>
        )}
        <div className="issues-list-surface issues-skeleton" aria-busy="true" aria-hidden="true">
          {SKELETON_ROWS.map((idx) => (
            <div key={idx} className="issue-skeleton-row">
              <span className="skeleton-bar issue-skeleton-title" />
              <span className="skeleton-bar issue-skeleton-meta" />
              <span className="skeleton-bar issue-skeleton-tags" />
            </div>
          ))}
        </div>
      </div>
    );
  }

  if (hasData && issues.length === 0) {
    return (
      <div className="issues-list-empty-wrap">
        {loading && slowLoading && (
          <Banner tone="info" icon="clock">
            {t("web.issues_waiting_gh")}
          </Banner>
        )}
        <div className="issues-list-surface issues-empty-surface">
          <EmptyState
            icon="issue"
            title={t("web.issues_empty")}
            description={hasFilters ? t("web.issues_empty_filtered") : undefined}
            action={
              hasFilters && onClearFilters ? (
                <Button variant="secondary" size="sm" onClick={onClearFilters}>
                  {t("web.issues_clear_filters")}
                </Button>
              ) : undefined
            }
          />
        </div>
      </div>
    );
  }

  return (
    <div className="issues-list-content">
      {loading && slowLoading && (
        <Banner tone="info" icon="clock">
          {t("web.issues_waiting_gh")}
        </Banner>
      )}
      <div className="issues-list-surface">
        <ul className="issues-list" role="list">
          {issues.map((item) => {
            const selected = selectedNumber === item.number;
            const relative = formatRelativeTime(item.updated_at, now, language);
            const labels = item.labels ?? [];
            const hasTags = labels.length > 0 || Boolean(item.bound_card);
            return (
              <li key={item.number} className="issue-row-item">
                <button
                  type="button"
                  className={selected ? "issue-row issue-row-selected" : "issue-row"}
                  aria-current={selected ? "true" : undefined}
                  onClick={() => onSelect(item.number)}
                >
                  <span className="issue-row-title">{item.title}</span>
                  <span className="issue-row-meta">
                    <span className="issue-row-number">#{item.number}</span>
                    {relative !== "" && (
                      <>
                        <span className="issue-meta-sep" aria-hidden="true">
                          ·
                        </span>
                        <span>{relative}</span>
                      </>
                    )}
                    {item.state === "closed" && (
                      <span className="issue-state-pill issue-state-closed">{t("web.issues_state_closed")}</span>
                    )}
                  </span>
                  {hasTags && (
                    <span className="issue-row-tags">
                      {item.bound_card && (
                        <span className="issue-bound-pill">
                          <Icon name="board" size={12} className="issue-bound-pill-icon" />
                          <span>{formatBoundCardState(item.bound_card.state, t)}</span>
                        </span>
                      )}
                      {labels.map((label) => (
                        <span key={label} className="issue-label-pill">
                          {label}
                        </span>
                      ))}
                    </span>
                  )}
                </button>
              </li>
            );
          })}
        </ul>
      </div>
    </div>
  );
}
