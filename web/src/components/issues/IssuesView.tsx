import { useCallback, useEffect, useMemo, useState } from "react";
import { ApiError, errorMessage, isAbort, type ApiClient } from "../../api";
import { useDebounced } from "../../hooks/useDebounced";
import type { LayoutTier } from "../../hooks/useLayoutTier";
import { useI18n } from "../../i18n";
import type { IssueActionName, IssueDetailResponse, IssuesListResponse, IssueStateFilter } from "../../typesIssues";
import { Banner, Button, EmptyState, FilterChip, SegmentedControl, SelectMenu, type SegmentOption, type SelectOption, type ToastMessage } from "../../ui";
import { IssueActionDialog } from "./IssueActionDialog";
import { IssueDetailPane } from "./IssueDetailPane";
import { IssueList } from "./IssueList";

interface IssuesViewProps {
  api: ApiClient;
  project: string;
  readOnly: boolean;
  layoutTier: LayoutTier;
  selectedNumber: number | null;
  search: string;
  stateFilter: IssueStateFilter;
  selectedLabels: readonly string[];
  knownLabels: readonly string[];
  cardTitlesById: ReadonlyMap<string, string>;
  refreshTick: number;
  onSelectIssue: (number: number) => void;
  onStateFilterChange: (state: IssueStateFilter) => void;
  onSelectedLabelsChange: (labels: string[]) => void;
  onClearSearch: () => void;
  onKnownLabels: (labels: readonly string[]) => void;
  onRepoChange?: (repo: { owner: string; name: string; url?: string } | null) => void;
  onOpenTask: (taskId: string) => void;
  onToast: (toast: ToastMessage) => void;
  onBoardChanged: () => void;
}

const STATES: readonly IssueStateFilter[] = ["open", "closed", "all"];
const SLOW_LOADING_MS = 5000;

export function IssuesView({
  api,
  project,
  readOnly,
  layoutTier,
  selectedNumber,
  search,
  stateFilter,
  selectedLabels,
  knownLabels,
  cardTitlesById,
  refreshTick,
  onSelectIssue,
  onStateFilterChange,
  onSelectedLabelsChange,
  onClearSearch,
  onKnownLabels,
  onRepoChange,
  onOpenTask,
  onToast,
  onBoardChanged,
}: IssuesViewProps) {
  const { t } = useI18n();
  const debouncedQuery = useDebounced(search.trim(), 300);
  const labelsKey = selectedLabels.join("\0");
  const [listData, setListData] = useState<IssuesListResponse | null>(null);
  const [listLoading, setListLoading] = useState(false);
  const [listSlow, setListSlow] = useState(false);
  const [listError, setListError] = useState<{ code: string; message: string } | null>(null);
  const [detail, setDetail] = useState<IssueDetailResponse | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailSlow, setDetailSlow] = useState(false);
  const [detailError, setDetailError] = useState<{ code: string; message: string } | null>(null);
  const [activeAction, setActiveAction] = useState<{ action: IssueActionName; number: number } | null>(null);
  const [localTick, setLocalTick] = useState(0);
  const [now, setNow] = useState(() => new Date());

  useEffect(() => {
    const timer = setInterval(() => setNow(new Date()), 60000);
    return () => clearInterval(timer);
  }, []);

  useEffect(() => {
    if (!listLoading) {
      setListSlow(false);
      return undefined;
    }
    setListSlow(false);
    const timer = setTimeout(() => setListSlow(true), SLOW_LOADING_MS);
    return () => clearTimeout(timer);
  }, [listLoading, project, stateFilter, labelsKey, debouncedQuery, refreshTick, localTick]);

  useEffect(() => {
    if (!detailLoading) {
      setDetailSlow(false);
      return undefined;
    }
    setDetailSlow(false);
    const timer = setTimeout(() => setDetailSlow(true), SLOW_LOADING_MS);
    return () => clearTimeout(timer);
  }, [detailLoading, project, selectedNumber, refreshTick, localTick]);

  const loadList = useCallback(
    async (signal?: AbortSignal) => {
      if (readOnly) {
        return;
      }
      setListLoading(true);
      setListError(null);
      const labels = labelsKey === "" ? [] : labelsKey.split("\0");
      try {
        const data = await api.issues(project, { state: stateFilter, labels, q: debouncedQuery }, signal);
        if (!signal?.aborted) {
          setListData(data);
          onRepoChange?.(data.repository ?? null);
          onKnownLabels((data.issues ?? []).flatMap((item) => item.labels ?? []));
          setListLoading(false);
        }
      } catch (failure) {
        if (!signal?.aborted && !isAbort(failure)) {
          const code = failure instanceof ApiError ? failure.code : "error";
          setListError({ code, message: errorMessage(failure) });
          setListLoading(false);
        }
      }
    },
    [api, project, readOnly, stateFilter, labelsKey, debouncedQuery, onRepoChange, onKnownLabels],
  );

  useEffect(() => {
    setListData(null);
    setListError(null);
    setActiveAction(null);
  }, [project]);

  useEffect(() => {
    if (readOnly) {
      return undefined;
    }
    const controller = new AbortController();
    void loadList(controller.signal);
    return () => controller.abort();
  }, [loadList, refreshTick, localTick, readOnly]);

  useEffect(() => {
    setActiveAction((current) => (current !== null && current.number === selectedNumber ? current : null));
    if (readOnly || selectedNumber === null) {
      setDetail(null);
      setDetailError(null);
      setDetailLoading(false);
      return undefined;
    }
    const controller = new AbortController();
    setDetailLoading(true);
    setDetailError(null);
    api
      .issue(project, selectedNumber, controller.signal)
      .then((data) => {
        if (!controller.signal.aborted) {
          setDetail(data);
          onRepoChange?.(data.repository ?? null);
          setDetailLoading(false);
        }
      })
      .catch((failure: unknown) => {
        if (!controller.signal.aborted && !isAbort(failure)) {
          const code = failure instanceof ApiError ? failure.code : "error";
          setDetailError({ code, message: errorMessage(failure) });
          setDetailLoading(false);
        }
      });
    return () => controller.abort();
  }, [api, project, selectedNumber, refreshTick, localTick, readOnly, onRepoChange]);

  const stateOptions = useMemo<readonly SegmentOption<IssueStateFilter>[]>(
    () => STATES.map((item) => ({ value: item, label: t(`web.issues_state_${item}`) })),
    [t],
  );

  const labelOptions = useMemo<readonly SelectOption[]>(() => {
    const merged = new Set<string>(knownLabels);
    for (const label of selectedLabels) {
      if (label !== "") {
        merged.add(label);
      }
    }
    return Array.from(merged)
      .sort((a, b) => a.localeCompare(b))
      .map((label) => ({ value: label, label }));
  }, [knownLabels, selectedLabels]);

  if (readOnly) {
    return (
      <div className="shell-issues-page" aria-label={t("web.nav_issues")}>
        <Banner tone="info">{t("web.issues_readonly_banner")}</Banner>
      </div>
    );
  }

  const narrowDetail = layoutTier === "narrow" && selectedNumber !== null;
  const narrowList = layoutTier === "narrow" && selectedNumber === null;
  const hasFilters = stateFilter !== "open" || selectedLabels.length > 0 || debouncedQuery !== "";

  const retryAll = () => setLocalTick((v) => v + 1);

  const listWarnings = listData?.warnings ?? [];

  const renderIssueError = (err: { code: string; message: string }, kind: "list" | "detail") => {
    const isUnavailable = err.code === "issues_unavailable";
    const isUnauth = err.code === "issues_unauthenticated";
    const icon = isUnavailable ? "warning" : isUnauth ? "lock" : "error";
    const title = isUnavailable
      ? t("web.issues_unavailable_title")
      : isUnauth
        ? t("web.issues_unauthenticated_title")
        : kind === "list"
          ? t("web.issues_error_title")
          : t("web.issues_detail_error_title");
    const description = isUnavailable
      ? t("web.issues_unavailable")
      : isUnauth
        ? t("web.issues_unauthenticated")
        : kind === "list"
          ? t("web.issues_error", err.message)
          : t("web.issues_detail_error", err.message);

    return (
      <div className="issues-error-surface" role="alert">
        <EmptyState
          icon={icon}
          title={title}
          description={
            <>
              <span>{description}</span>
              {(isUnavailable || isUnauth) && err.message !== "" && (
                <span className="issues-error-detail">{err.message}</span>
              )}
            </>
          }
          action={
            <Button variant="secondary" size="sm" onClick={retryAll}>
              {t("web.retry")}
            </Button>
          }
        />
      </div>
    );
  };

  return (
    <div className="shell-issues-page" aria-label={t("web.nav_issues")}>
      {!narrowDetail && (
        <div className="issues-toolbar">
          <div className="issues-filters">
            <SegmentedControl
              label={t("web.issues_state_label")}
              options={stateOptions}
              value={stateFilter}
              onChange={onStateFilterChange}
            />
            <SelectMenu
              multiple
              ariaLabel={t("web.issues_label_filter")}
              placeholder={t("web.issues_label_select")}
              emptyLabel={t("web.issues_label_empty")}
              options={labelOptions}
              value={selectedLabels}
              onChange={onSelectedLabelsChange}
              className="issues-label-select"
            />
          </div>
          {selectedLabels.length > 0 && (
            <div className="issues-selected-chips" role="group" aria-label={t("web.issues_selected_labels")}>
              {selectedLabels.map((label) => (
                <FilterChip
                  key={label}
                  label={label}
                  compact
                  onRemove={() => onSelectedLabelsChange(selectedLabels.filter((item) => item !== label))}
                  removeLabel={t("web.issues_remove_label", label)}
                />
              ))}
            </div>
          )}
        </div>
      )}

      {!narrowDetail && listWarnings.length > 0 && (
        <Banner tone="warning">
          <ul className="issue-warnings-list" aria-label={t("web.warnings_title")}>
            {listWarnings.map((warning) => (
              <li key={warning}>{warning}</li>
            ))}
          </ul>
        </Banner>
      )}

      {listError !== null && !narrowDetail ? (
        renderIssueError(listError, "list")
      ) : (
        <div
          className={[
            "issues-split",
            narrowDetail ? "issues-split-detail" : "",
            narrowList ? "issues-split-list" : "",
          ]
            .filter(Boolean)
            .join(" ")}
        >
          {!narrowDetail && (
            <section className="issues-list-pane" aria-label={t("web.issues_list_label")} aria-busy={listLoading}>
              <IssueList
                issues={listData?.issues ?? []}
                selectedNumber={selectedNumber}
                loading={listLoading}
                slowLoading={listSlow}
                hasData={listData !== null}
                hasFilters={hasFilters}
                now={now}
                onSelect={onSelectIssue}
                onClearFilters={
                  hasFilters
                    ? () => {
                        onStateFilterChange("open");
                        onSelectedLabelsChange([]);
                        onClearSearch();
                      }
                    : undefined
                }
              />
            </section>
          )}

          {!narrowList && (
            <section className="issues-detail-pane" aria-busy={detailLoading}>
              {selectedNumber === null && (
                <div className="issues-detail-placeholder">
                  <EmptyState icon="issue" title={t("web.issues_select_hint")} />
                </div>
              )}
              {selectedNumber !== null && detailError !== null && renderIssueError(detailError, "detail")}
              {selectedNumber !== null && detailLoading && detail?.number !== selectedNumber && detailError === null && (
                <div className="issues-detail-skeleton-wrap">
                  <p className="visually-hidden" role="status" aria-live="polite">
                    {detailSlow ? t("web.issues_waiting_gh") : t("web.loading")}
                  </p>
                  {detailSlow && (
                    <Banner tone="info" icon="clock">
                      {t("web.issues_waiting_gh")}
                    </Banner>
                  )}
                  <div className="issue-detail-surface issues-skeleton" aria-busy="true" aria-hidden="true">
                    <span className="skeleton-bar issue-skeleton-detail-title" />
                    <span className="skeleton-bar issue-skeleton-meta" />
                    <span className="skeleton-bar issue-skeleton-body" />
                    <span className="skeleton-bar issue-skeleton-body-short" />
                  </div>
                </div>
              )}
              {detail && detail.number === selectedNumber && (
                <IssueDetailPane
                  detail={detail}
                  cardTitlesById={cardTitlesById}
                  onAction={(nextAction) => setActiveAction({ action: nextAction, number: detail.number })}
                />
              )}
            </section>
          )}
        </div>
      )}

      {activeAction !== null && detail && detail.number === activeAction.number && selectedNumber === activeAction.number && (
        <IssueActionDialog
          key={`${activeAction.number}-${activeAction.action}`}
          api={api}
          project={project}
          issue={detail}
          action={activeAction.action}
          onClose={() => setActiveAction(null)}
          onDone={({ text, taskId }) => {
            setActiveAction(null);
            onToast({
              kind: "success",
              text,
              action: taskId ? { label: t("web.issues_view_card"), onClick: () => onOpenTask(taskId) } : undefined,
            });
            setLocalTick((v) => v + 1);
            onBoardChanged();
          }}
        />
      )}
    </div>
  );
}
