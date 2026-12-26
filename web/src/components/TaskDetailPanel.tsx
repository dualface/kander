import { useEffect, useMemo, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from "react";
import type { ApiClient } from "../api";
import { taskHash } from "../hooks/useHashRoute";
import type { LayoutTier } from "../hooks/useLayoutTier";
import { useI18n } from "../i18n";
import type { ActionName, TaskDetail } from "../types";
import { Button, Icon, IconButton, Menu, Sheet, Spinner, type IconName, type MenuGroup, type MenuItem } from "../ui";
import { focusables, isComposingKey, isEditableElement, isTopOverlay, popOverlay, pushOverlay, trapTabKey } from "../ui/overlay";
import { actionIcon, actionLabelKey, splitActions, visibleActions } from "./ActionBar";
import { cardExecutor, cardStatus, formatCardStatus } from "./cardStatus";
import { DetailMeta } from "./DetailMeta";
import { DetailTabs, SOURCE_ISSUE_JSON_PATH } from "./DetailTabs";
import { DocumentView } from "./DocumentView";

export interface OpenMenuRequest {
  taskId: string;
  tick: number;
}

interface TaskDetailPanelProps {
  api: ApiClient;
  project: string;
  taskId: string;
  detail: TaskDetail | null;
  loading: boolean;
  error: string;
  tick: number;
  now: Date;
  layoutTier: LayoutTier;
  capabilities: Record<string, boolean>;
  busyAction: ActionName | null;
  readOnly?: boolean;
  openMenuRequest?: OpenMenuRequest | null;
  onAction: (action: ActionName) => void;
  onCopyTaskId: (taskId: string) => void;
  onCopyCommand: (command: string) => void;
  onOpenTask: (taskId: string) => void;
  onFocusSearch: () => void;
  onRetry: () => void;
  onClose: () => void;
}

function fallbackStatusIcon(detail: TaskDetail): IconName {
  if (detail.start_problem) {
    return "warning";
  }
  switch (detail.state) {
    case "done":
      return "check";
    case "archived":
      return "archive";
    case "trash":
      return "trash";
    default:
      return "clock";
  }
}

export function TaskDetailPanel(props: TaskDetailPanelProps) {
  const { t, language } = useI18n();
  const { detail, layoutTier, taskId, openMenuRequest, readOnly = false } = props;
  const isMediumOverlay = layoutTier === "medium";
  const isNarrow = layoutTier === "narrow";

  const panelRef = useRef<HTMLElement>(null);
  const overlayIdRef = useRef<symbol>(Symbol("task-detail-overlay"));
  const onCloseRef = useRef(props.onClose);
  onCloseRef.current = props.onClose;
  const onFocusSearchRef = useRef(props.onFocusSearch);
  onFocusSearchRef.current = props.onFocusSearch;

  const [localMenuTick, setLocalMenuTick] = useState(0);
  const [jsonDocOpen, setJsonDocOpen] = useState(false);
  const handledReqTickRef = useRef(0);

  useEffect(() => {
    setJsonDocOpen(false);
  }, [taskId]);

  useEffect(() => {
    if (
      openMenuRequest &&
      openMenuRequest.taskId === taskId &&
      openMenuRequest.tick > handledReqTickRef.current &&
      detail !== null &&
      detail.task_id === taskId
    ) {
      handledReqTickRef.current = openMenuRequest.tick;
      setLocalMenuTick((value) => value + 1);
    }
  }, [openMenuRequest, taskId, detail]);

  useEffect(() => {
    if (!isMediumOverlay) {
      return;
    }
    const overlayId = overlayIdRef.current;
    pushOverlay(overlayId);

    const root = panelRef.current;
    if (root && !root.contains(document.activeElement)) {
      const target = focusables(root)[0] ?? root;
      target.focus();
    }

    const onWindowKeyDown = (event: KeyboardEvent) => {
      if (!isTopOverlay(overlayId) || isComposingKey(event)) {
        return;
      }
      if (event.key === "Escape") {
        event.preventDefault();
        event.stopImmediatePropagation();
        onCloseRef.current();
        return;
      }
      if (event.key === "Tab") {
        const toastRegion = document.querySelector<HTMLElement>(".ui-toast-region");
        trapTabKey(event, panelRef.current, toastRegion ? [toastRegion] : undefined);
        return;
      }
      if (
        event.key === "m" &&
        !event.ctrlKey &&
        !event.metaKey &&
        !event.altKey &&
        !event.shiftKey &&
        !isEditableElement(event.target)
      ) {
        event.preventDefault();
        setLocalMenuTick((value) => value + 1);
        return;
      }
      if (
        event.key === "/" &&
        !event.ctrlKey &&
        !event.metaKey &&
        !event.altKey &&
        !event.shiftKey &&
        !isEditableElement(event.target)
      ) {
        event.preventDefault();
        event.stopImmediatePropagation();
        onFocusSearchRef.current();
      }
    };

    window.addEventListener("keydown", onWindowKeyDown, true);
    return () => {
      popOverlay(overlayId);
      window.removeEventListener("keydown", onWindowKeyDown, true);
    };
  }, [isMediumOverlay]);

  const actions = useMemo(
    () => (detail && !readOnly ? visibleActions(detail, props.capabilities) : []),
    [detail, readOnly, props.capabilities],
  );
  const { primary, secondary } = useMemo(
    () => (detail ? splitActions(detail.state, actions) : { primary: null, secondary: [] }),
    [detail, actions],
  );

  const hasSourceIssueJson = Boolean(detail?.documents.some((doc) => doc.path === SOURCE_ISSUE_JSON_PATH));
  const flowAction = detail?.flow?.action?.trim() ?? "";

  const moreGroups = useMemo<readonly MenuGroup[]>(() => {
    const mainItems: MenuItem[] = [];
    for (const name of secondary) {
      if (name === "archive" || name === "trash") {
        continue;
      }
      mainItems.push({
        id: name,
        label: t(actionLabelKey(name)),
        icon: actionIcon(name),
        disabled: props.busyAction !== null,
        onSelect: () => props.onAction(name),
      });
    }

    mainItems.push({
      id: "copy-id",
      label: t("web.detail_copy_id"),
      icon: "copy",
      onSelect: () => props.onCopyTaskId(taskId),
    });

    if (flowAction !== "") {
      mainItems.push({
        id: "copy-command",
        label: t("web.detail_copy_command"),
        icon: "copy",
        onSelect: () => props.onCopyCommand(flowAction),
      });
    }

    if (hasSourceIssueJson) {
      mainItems.push({
        id: "source-issue-json",
        label: t("web.detail_source_issue_json"),
        icon: "issue",
        onSelect: () => setJsonDocOpen(true),
      });
    }

    if (secondary.includes("archive")) {
      mainItems.push({
        id: "archive",
        label: t(actionLabelKey("archive")),
        icon: actionIcon("archive"),
        disabled: props.busyAction !== null,
        onSelect: () => props.onAction("archive"),
      });
    }

    const groups: MenuGroup[] = [{ id: "detail-more-main", items: mainItems }];
    if (secondary.includes("trash")) {
      groups.push({
        id: "detail-more-danger",
        items: [
          {
            id: "trash",
            label: t(actionLabelKey("trash")),
            icon: actionIcon("trash"),
            danger: true,
            disabled: props.busyAction !== null,
            onSelect: () => props.onAction("trash"),
          },
        ],
      });
    }
    return groups;
  }, [secondary, t, props.busyAction, props.onAction, props.onCopyTaskId, props.onCopyCommand, taskId, flowAction, hasSourceIssueJson]);

  const statusInfo = useMemo(
    () => (detail ? cardStatus(detail, props.now, language) : null),
    [detail, props.now, language],
  );
  const executor = useMemo(() => (detail ? cardExecutor(detail) : null), [detail]);
  const unsatisfiedPrereqs = useMemo(
    () => (detail?.prerequisites ?? []).filter((prereq) => !prereq.satisfied),
    [detail?.prerequisites],
  );

  const statusTone = statusInfo ? statusInfo.tone : detail?.start_problem ? "attention" : "muted";
  const statusIcon: IconName = statusInfo ? statusInfo.icon : detail ? fallbackStatusIcon(detail) : "clock";
  const statusHeadline = detail
    ? statusInfo
      ? formatCardStatus(statusInfo, t)
      : detail.start_problem
        ? t("web.start_problem_title")
        : t(`web.col_${detail.state}`)
    : "";

  let statusSubline = "";
  if (detail) {
    if (executor !== null) {
      statusSubline = [executor.agent, executor.host].filter(Boolean).join(" · ");
    } else if ((detail.state === "backlog" || detail.state === "todo") && detail.flow?.status === "active" && detail.flow.host) {
      statusSubline = t("web.detail_authorized_host", detail.flow.host);
    }
  }

  const onOverlayKeyDown = (event: ReactKeyboardEvent<HTMLElement>) => {
    if (!isMediumOverlay || event.defaultPrevented) {
      return;
    }
    if (event.key === "Escape" && isTopOverlay(overlayIdRef.current)) {
      event.preventDefault();
      event.stopPropagation();
      props.onClose();
      return;
    }
    if (event.key === "Tab" && isTopOverlay(overlayIdRef.current)) {
      const toastRegion = document.querySelector<HTMLElement>(".ui-toast-region");
      trapTabKey(event, panelRef.current, toastRegion ? [toastRegion] : undefined);
    }
  };

  const panelClasses = [
    "detail",
    isMediumOverlay ? "detail-overlay" : "",
    isNarrow ? "detail-narrow" : "",
  ]
    .filter(Boolean)
    .join(" ");

  const panel = (
    <aside
      ref={panelRef}
      className={panelClasses}
      role={isMediumOverlay ? "dialog" : undefined}
      aria-modal={isMediumOverlay ? "true" : undefined}
      aria-label={t("web.detail_label")}
      aria-busy={props.loading}
      tabIndex={isMediumOverlay ? -1 : undefined}
      onKeyDown={onOverlayKeyDown}
    >
      <div className="detail-bar">
        {isNarrow && (
          <IconButton
            icon="back"
            variant="floating"
            size="md"
            label={t("web.detail_back")}
            onClick={props.onClose}
          />
        )}
        {detail && <span className="detail-state-badge">{t(`web.col_${detail.state}`)}</span>}
        <span className="detail-bar-spacer" />
        <Menu
          groups={moreGroups}
          label={t("web.more_actions")}
          align="end"
          openTick={localMenuTick}
          className="detail-more-trigger"
        />
        {!isNarrow && (
          <IconButton
            icon="close"
            variant="floating"
            size="md"
            label={t("web.close")}
            onClick={props.onClose}
          />
        )}
      </div>

      <div className="detail-body">
        <div className="detail-heading">
          <h2 className="detail-title">{detail ? detail.title : taskId}</h2>
          <div className="detail-id-row">
            <code className="detail-id-text">{taskId}</code>
            <IconButton
              icon="copy"
              variant="ghost"
              size="sm"
              label={t("web.detail_copy_id")}
              onClick={() => props.onCopyTaskId(taskId)}
            />
          </div>
        </div>

        {props.error !== "" && (
          <div className="detail-error-box" role="alert">
            <p className="detail-error-text">{t("web.detail_error", props.error)}</p>
            <Button variant="secondary" size="sm" onClick={props.onRetry}>
              {t("web.retry")}
            </Button>
          </div>
        )}

        {detail === null && props.error === "" && (
          <div className="detail-loading-box">
            <Spinner size="page" label={t("web.detail_loading")} />
          </div>
        )}

        {detail && (
          <>
            {detail.warnings && detail.warnings.length > 0 && (
              <ul className="warnings" aria-label={t("web.warnings_title")}>
                {detail.warnings.map((warning) => (
                  <li key={warning}>{warning}</li>
                ))}
              </ul>
            )}

            <section className={`detail-status detail-status-${statusTone}`} aria-label={t("web.detail_status_label")}>
              <div className="detail-status-top">
                <span className={`detail-status-icon detail-status-icon-${statusTone}`} aria-hidden="true">
                  <Icon name={statusIcon} size={18} spin={statusTone === "running"} />
                </span>
                <div className="detail-status-text">
                  <strong className="detail-status-headline">{statusHeadline}</strong>
                  {statusSubline !== "" && <span className="detail-status-sub">{statusSubline}</span>}
                  {detail.start_problem && (
                    <p className="detail-start-problem" role="note">
                      {statusInfo ? `${t("web.start_problem_title")} ${detail.start_problem}` : detail.start_problem}
                    </p>
                  )}
                </div>
                {primary !== null && (
                  <Button
                    variant="primary"
                    size="sm"
                    icon={actionIcon(primary)}
                    disabled={readOnly || props.busyAction !== null}
                    busy={props.busyAction === primary}
                    onClick={() => props.onAction(primary)}
                    className="detail-primary-btn"
                  >
                    {t(actionLabelKey(primary))}
                  </Button>
                )}
              </div>

              {unsatisfiedPrereqs.length > 0 && (
                <div className="detail-prereqs">
                  <span className="detail-prereqs-label">{t("web.detail_waiting_prereqs")}</span>
                  <ul className="detail-prereqs-list">
                    {unsatisfiedPrereqs.map((prereq) => (
                      <li key={prereq.task_id}>
                        <a
                          href={taskHash(prereq.task_id)}
                          className="detail-prereq-link"
                          onClick={(event) => {
                            event.preventDefault();
                            props.onOpenTask(prereq.task_id);
                          }}
                        >
                          <span className="detail-prereq-title">{prereq.title || prereq.task_id}</span>
                          <span className="badge detail-prereq-state">
                            {prereq.state ? t(`web.col_${prereq.state}`) : t("web.detail_prereq_unknown")}
                          </span>
                        </a>
                      </li>
                    ))}
                  </ul>
                </div>
              )}
            </section>

            <DetailTabs
              key={detail.task_id}
              api={props.api}
              project={props.project}
              detail={detail}
              tick={props.tick}
              historyEnabled={props.capabilities.history !== false}
            />

            <DetailMeta detail={detail} onOpenTask={props.onOpenTask} />
          </>
        )}
      </div>

      {detail && jsonDocOpen && (
        <Sheet
          title={t("web.detail_source_issue_json")}
          onClose={() => setJsonDocOpen(false)}
          wide
        >
          <DocumentView
            api={props.api}
            project={props.project}
            detail={detail}
            path={SOURCE_ISSUE_JSON_PATH}
            tick={props.tick}
          />
        </Sheet>
      )}
    </aside>
  );

  if (isMediumOverlay) {
    return (
      <div
        className="detail-scrim"
        onMouseDown={(event) => {
          if (event.target === event.currentTarget) {
            props.onClose();
          }
        }}
      >
        {panel}
      </div>
    );
  }

  return panel;
}
