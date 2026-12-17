import { useCallback, useEffect, useState } from "react";
import { ApiError, errorMessage, isAbort, type ApiClient } from "../../api";
import { formatTime } from "../../format";
import { useDebounced } from "../../hooks/useDebounced";
import { taskHash } from "../../hooks/useHashRoute";
import { useI18n } from "../../i18n";
import type { IssueActionName, IssueDetailResponse, IssuesListResponse, IssueStateFilter } from "../../typesM3";
import type { ToastMessage } from "../Toast";
import { IssueActionDialog } from "./IssueActionDialog";
import { IssueDetailPane } from "./IssueDetailPane";
import { safeExternalUrl } from "./safeUrl";

interface IssuesViewProps {
  api: ApiClient;
  project: string;
  readOnly: boolean;
  refreshTick: number;
  onToast: (toast: ToastMessage) => void;
  onBoardChanged: () => void;
}

const STATES: IssueStateFilter[] = ["open", "closed", "all"];

export function IssuesView({ api, project, readOnly, refreshTick, onToast, onBoardChanged }: IssuesViewProps) {
  const { t, language } = useI18n();
  const [stateFilter, setStateFilter] = useState<IssueStateFilter>("open");
  const [labelInput, setLabelInput] = useState("");
  const [searchInput, setSearchInput] = useState("");
  const debouncedLabels = useDebounced(labelInput, 300);
  const debouncedQuery = useDebounced(searchInput.trim(), 300);
  const [listData, setListData] = useState<IssuesListResponse | null>(null);
  const [listLoading, setListLoading] = useState(false);
  const [listError, setListError] = useState<{ code: string; message: string } | null>(null);
  const [selectedNumber, setSelectedNumber] = useState<number | null>(null);
  const [detail, setDetail] = useState<IssueDetailResponse | null>(null);
  const [detailLoading, setDetailLoading] = useState(false);
  const [detailError, setDetailError] = useState("");
  const [activeAction, setActiveAction] = useState<IssueActionName | null>(null);
  const [localTick, setLocalTick] = useState(0);

  const loadList = useCallback(
    async (signal?: AbortSignal) => {
      if (readOnly) {
        return;
      }
      setListLoading(true);
      setListError(null);
      const labels = debouncedLabels
        .split(",")
        .map((item) => item.trim())
        .filter((item) => item !== "");
      try {
        const data = await api.issues(project, { state: stateFilter, labels, q: debouncedQuery }, signal);
        setListData(data);
        setListLoading(false);
      } catch (failure) {
        if (!isAbort(failure)) {
          const code = failure instanceof ApiError ? failure.code : "error";
          setListError({ code, message: errorMessage(failure) });
          setListLoading(false);
        }
      }
    },
    [api, project, readOnly, stateFilter, debouncedLabels, debouncedQuery],
  );

  useEffect(() => {
    if (readOnly) {
      return undefined;
    }
    const controller = new AbortController();
    void loadList(controller.signal);
    return () => controller.abort();
  }, [loadList, refreshTick, localTick, readOnly]);

  useEffect(() => {
    if (readOnly || selectedNumber === null) {
      return undefined;
    }
    const controller = new AbortController();
    setDetailLoading(true);
    setDetailError("");
    api
      .issue(project, selectedNumber, controller.signal)
      .then((data) => {
        if (!controller.signal.aborted) {
          setDetail(data);
          setDetailLoading(false);
        }
      })
      .catch((failure: unknown) => {
        if (!controller.signal.aborted && !isAbort(failure)) {
          setDetailError(errorMessage(failure));
          setDetailLoading(false);
        }
      });
    return () => controller.abort();
  }, [api, project, selectedNumber, refreshTick, localTick, readOnly]);

  if (readOnly) {
    return (
      <main className="page-shell" aria-label={t("web.nav_issues")}>
        <div className="page-head">
          <div>
            <h1 className="page-title">{t("web.issues_title")}</h1>
            <p className="muted">{t("web.issues_subtitle")}</p>
          </div>
        </div>
        <div className="banner banner-info" role="status">
          {t("web.issues_readonly_banner")}
        </div>
      </main>
    );
  }

  const repoUrl = safeExternalUrl(listData?.repository.url);

  return (
    <main className="page-shell" aria-label={t("web.nav_issues")}>
      <div className="page-head">
        <div>
          <h1 className="page-title">{t("web.issues_title")}</h1>
          <p className="muted">
            {listData?.repository ? (
              <>
                {listData.repository.owner}/{listData.repository.name}
                {repoUrl && (
                  <>
                    {" · "}
                    <a href={repoUrl} target="_blank" rel="noopener noreferrer" className="external-link">
                      {t("web.issues_open_repo")}
                    </a>
                  </>
                )}
              </>
            ) : (
              t("web.issues_subtitle")
            )}
          </p>
        </div>
        <div className="page-actions">
          <button type="button" className="button" disabled={listLoading} onClick={() => setLocalTick((v) => v + 1)}>
            {t("web.issues_refresh")}
          </button>
        </div>
      </div>

      <div className="issues-filters">
        <div className="segmented" role="tablist" aria-label={t("web.issues_state_label")}>
          {STATES.map((item) => (
            <button
              key={item}
              type="button"
              role="tab"
              aria-selected={stateFilter === item}
              className={stateFilter === item ? "segment segment-active" : "segment"}
              onClick={() => setStateFilter(item)}
            >
              {t(`web.issues_state_${item}`)}
            </button>
          ))}
        </div>
        <label className="field">
          <span className="visually-hidden">{t("web.issues_label_filter")}</span>
          <input type="text" value={labelInput} placeholder={t("web.issues_label_placeholder")} onChange={(event) => setLabelInput(event.target.value)} />
        </label>
        <label className="field field-search">
          <span className="visually-hidden">{t("web.issues_search_label")}</span>
          <input type="search" value={searchInput} placeholder={t("web.issues_search_placeholder")} onChange={(event) => setSearchInput(event.target.value)} />
        </label>
      </div>

      {listData && listData.warnings.length > 0 && (
        <ul className="banner banner-warning" aria-label={t("web.warnings_title")}>
          {listData.warnings.map((warning) => (
            <li key={warning}>{warning}</li>
          ))}
        </ul>
      )}

      {listError !== null && (
        <div className="panel-card state-box" role="alert">
          <p>
            {listError.code === "issues_unavailable"
              ? t("web.issues_unavailable")
              : listError.code === "issues_unauthenticated"
                ? t("web.issues_unauthenticated")
                : t("web.issues_error", listError.message)}
          </p>
          <p className="muted">{listError.message}</p>
          <div>
            <button type="button" className="button" onClick={() => setLocalTick((v) => v + 1)}>
              {t("web.retry")}
            </button>
          </div>
        </div>
      )}

      {listError === null && (
        <div className="issues-layout">
          <section className="panel-card issues-list-panel" aria-label={t("web.issues_list_label")} aria-busy={listLoading}>
            {listLoading && listData === null ? (
              <p className="muted">{t("web.loading")}</p>
            ) : listData && listData.issues.length === 0 ? (
              <p className="muted">{t("web.issues_empty")}</p>
            ) : (
              <ul className="issues-list">
                {(listData?.issues ?? []).map((item) => {
                  const selected = selectedNumber === item.number;
                  return (
                    <li key={item.number} className={selected ? "issue-item issue-item-active" : "issue-item"}>
                      <button
                        type="button"
                        className="issue-item-button"
                        aria-current={selected ? "true" : undefined}
                        onClick={() => setSelectedNumber(item.number)}
                      >
                        <div className="issue-item-head">
                          <span className="issue-number">#{item.number}</span>
                          <span className={`badge issue-state-${item.state}`}>{t(`web.issues_state_${item.state}`)}</span>
                          {item.updated_at && <span className="muted">{formatTime(item.updated_at, language)}</span>}
                        </div>
                        <div className="issue-item-title">{item.title}</div>
                        {item.labels.length > 0 && (
                          <div className="issue-labels">
                            {item.labels.map((label) => (
                              <span key={label} className="badge">
                                {label}
                              </span>
                            ))}
                          </div>
                        )}
                      </button>
                      {item.bound_card && (
                        <div className="issue-item-bound">
                          <span className="badge badge-type">{t("web.issues_bound_badge")}</span>
                          <a href={taskHash(item.bound_card.task_id)} className="bound-card-link">
                            {item.bound_card.task_id}
                          </a>
                          <span className="badge">{item.bound_card.state}</span>
                        </div>
                      )}
                    </li>
                  );
                })}
              </ul>
            )}
          </section>

          <section className="issues-detail-panel" aria-busy={detailLoading}>
            {selectedNumber === null && <p className="panel-card muted">{t("web.issues_select_hint")}</p>}
            {selectedNumber !== null && detailError !== "" && (
              <div className="panel-card state-box" role="alert">
                <p>{t("web.issues_detail_error", detailError)}</p>
                <button type="button" className="button" onClick={() => setLocalTick((v) => v + 1)}>
                  {t("web.retry")}
                </button>
              </div>
            )}
            {selectedNumber !== null && detailLoading && detail?.number !== selectedNumber && detailError === "" && (
              <p className="panel-card muted">{t("web.loading")}</p>
            )}
            {detail && detail.number === selectedNumber && <IssueDetailPane detail={detail} onAction={setActiveAction} />}
          </section>
        </div>
      )}

      {activeAction !== null && detail && (
        <IssueActionDialog
          api={api}
          project={project}
          issue={detail}
          action={activeAction}
          onClose={() => setActiveAction(null)}
          onDone={(message) => {
            setActiveAction(null);
            onToast({ kind: "success", text: message });
            setLocalTick((v) => v + 1);
            onBoardChanged();
          }}
        />
      )}
    </main>
  );
}
