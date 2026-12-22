import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import { errorMessage, type ApiClient } from "./api";
import { ActionLayer } from "./components/ActionLayer";
import { Board, BoardSkeleton } from "./components/Board";
import { moveBoardSelection, moveColumnCardSelection, stepNarrowColumn } from "./components/boardModel";
import { IssuesView } from "./components/issues/IssuesView";
import { safeExternalUrl } from "./components/issues/safeUrl";
import { UnsavedChangesDialog } from "./components/options/SaveBar";
import { SettingsView } from "./components/settings/SettingsView";
import { PageHeader } from "./components/shell/PageHeader";
import { Sidebar } from "./components/shell/Sidebar";
import { ShortcutsModal } from "./components/ShortcutsModal";
import { TaskDetailPanel } from "./components/TaskDetailPanel";
import { useBoard } from "./hooks/useBoard";
import { useBoardViewState } from "./hooks/useBoardViewState";
import { useDebounced } from "./hooks/useDebounced";
import { useDebouncedRefresh } from "./hooks/useDebouncedRefresh";
import { useEventStream } from "./hooks/useEventStream";
import { closeIssueRoute, closeTaskRoute, navigateIssue, navigateTask, useAppRoute } from "./hooks/useHashRoute";
import { useDetailCollapsesSidebar, useLayoutTier } from "./hooks/useLayoutTier";
import { useNavigationGuard } from "./hooks/useNavigationGuard";
import { useShortcuts } from "./hooks/useShortcuts";
import { useTaskActions } from "./hooks/useTaskActions";
import { useTaskDetail } from "./hooks/useTaskDetail";
import { useI18n } from "./i18n";
import type { Meta, ProjectEntry, ThemeChoice } from "./types";
import type { IssueStateFilter } from "./typesIssues";
import { AlertDialog, Button, Icon, Toast, type MenuGroup, type ToastMessage } from "./ui";

interface WorkspaceProps {
  api: ApiClient;
  meta: Meta;
  theme: ThemeChoice;
  onTheme: (theme: ThemeChoice) => void;
  onLanguage: (language: string) => Promise<void>;
  sessionLost: boolean;
}

interface IssueRepoSummary {
  owner: string;
  name: string;
  url?: string;
}

function nextTheme(current: ThemeChoice): ThemeChoice {
  if (current === "auto") {
    return "light";
  }
  if (current === "light") {
    return "dark";
  }
  return "auto";
}

export function Workspace({ api, meta, theme, onTheme, onLanguage, sessionLost }: WorkspaceProps) {
  const { t, language } = useI18n();
  const projects = useMemo<ProjectEntry[]>(
    () => (meta.projects && meta.projects.length > 0 ? meta.projects : [{ id: meta.active_project.id, name: meta.active_project.name, is_local_cwd: true }]),
    [meta.active_project.id, meta.active_project.name, meta.projects],
  );
  const [selectedProjectId, setSelectedProjectId] = useState(meta.active_project.id);
  const currentProject = projects.find((item) => item.id === selectedProjectId) ?? projects[0];
  const project = currentProject.name;
  const isReadOnly = !currentProject.is_local_cwd;
  const capabilities = meta.capabilities;

  const [search, setSearch] = useState("");
  const query = useDebounced(search.trim(), 300);
  const [issueSearch, setIssueSearch] = useState("");
  const [issueStateFilter, setIssueStateFilter] = useState<IssueStateFilter>("open");
  const [issueLabels, setIssueLabels] = useState<string[]>([]);
  const [issueKnownLabels, setIssueKnownLabels] = useState<string[]>([]);
  const [issueRepo, setIssueRepo] = useState<IssueRepoSummary | null>(null);
  const [includeArchived, setIncludeArchived] = useState(false);

  const board = useBoard(api, project, includeArchived, query);
  const route = useAppRoute();
  const { view, taskId, issueNumber, settingsSection, hasExplicitSettingsSection } = route;
  const layoutTier = useLayoutTier();
  const detailCollapsesSidebar = useDetailCollapsesSidebar();

  const [tick, setTick] = useState(0);
  const [viewRefreshTick, setViewRefreshTick] = useState(0);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const [pendingSearchFocus, setPendingSearchFocus] = useState(false);
  const searchInputRef = useRef<HTMLInputElement>(null);
  const sidebarButtonRef = useRef<HTMLButtonElement>(null);
  const shellMainRef = useRef<HTMLDivElement>(null);
  const sidebarId = useId();

  const detail = useTaskDetail(api, project, view === "board" ? taskId : null, language, tick);
  const [toast, setToast] = useState<ToastMessage | null>(null);
  const reloadBoard = board.reload;

  const focusSearchFallback = useCallback(() => {
    if (searchInputRef.current) {
      searchInputRef.current.focus();
    } else {
      setPendingSearchFocus(true);
    }
  }, []);

  const boardView = useBoardViewState({
    boardData: board.data,
    query,
    view,
    taskId,
    layoutTier,
    language,
    pendingSearchFocus,
    onFocusSearchFallback: focusSearchFallback,
  });

  const {
    boardNow,
    groupedCards,
    displayedCols,
    activeNarrowColumn,
    setSelectedCardId,
    setNarrowColumnChoice,
    visibleSelectedCardId,
    statusMap,
    attentionItems,
    boardCounts,
    openMenuRequest,
    requestFocusCard,
    requestOpenMenu,
    resetForProject,
  } = boardView;

  const latest = useRef({ taskId, detail: detail.detail, cards: board.data?.tasks });
  useEffect(() => {
    latest.current = { taskId, detail: detail.detail, cards: board.data?.tasks };
  });

  const refreshAll = useCallback(() => {
    void reloadBoard();
    setTick((value) => value + 1);
  }, [reloadBoard]);

  const actions = useTaskActions({
    api,
    project,
    isReadOnly,
    latestRef: latest,
    refreshAll,
    setToast,
  });

  const applyProjectChange = useCallback(
    (nextId: string) => {
      setSelectedProjectId(nextId);
      resetForProject();
      actions.closeDialog();
      setToast(null);
      setIssueRepo(null);
      setIssueSearch("");
      setIssueStateFilter("open");
      setIssueLabels([]);
      setIssueKnownLabels([]);
      if (taskId !== null) {
        closeTaskRoute();
      } else if (issueNumber !== null) {
        closeIssueRoute();
      }
    },
    [taskId, issueNumber, resetForProject, actions],
  );

  const mergeIssueKnownLabels = useCallback((labels: readonly string[]) => {
    setIssueKnownLabels((previous) => {
      let changed = false;
      const seen = new Set(previous);
      for (const label of labels) {
        if (label !== "" && !seen.has(label)) {
          seen.add(label);
          changed = true;
        }
      }
      if (!changed) {
        return previous;
      }
      return Array.from(seen).sort((a, b) => a.localeCompare(b));
    });
  }, []);

  const cardTitlesById = useMemo(() => {
    const map = new Map<string, string>();
    for (const card of board.data?.tasks ?? []) {
      map.set(card.task_id, card.title);
    }
    return map;
  }, [board.data?.tasks]);

  const requestSearchFocus = useCallback(() => {
    setPendingSearchFocus(true);
  }, []);

  const nav = useNavigationGuard({
    view,
    taskId,
    issueNumber,
    settingsSection,
    hasExplicitSettingsSection,
    layoutTier,
    isReadOnly,
    selectedProjectId,
    applyProjectChange,
    onRequestSearchFocus: requestSearchFocus,
  });

  const hasBoardDetail = view === "board" && taskId !== null;
  const sidebarCollapsed = layoutTier !== "wide" || (hasBoardDetail && detailCollapsesSidebar);

  useEffect(() => {
    if (!sidebarCollapsed && drawerOpen) {
      setDrawerOpen(false);
    }
  }, [sidebarCollapsed, drawerOpen]);

  useEffect(() => {
    setDrawerOpen(false);
  }, [view, taskId, issueNumber, settingsSection, hasExplicitSettingsSection]);

  useEffect(() => {
    const el = shellMainRef.current;
    if (el) {
      el.inert = sidebarCollapsed && drawerOpen;
    }
  }, [sidebarCollapsed, drawerOpen]);

  const closeDrawer = useCallback((restoreFocus: boolean) => {
    setDrawerOpen(false);
    if (restoreFocus) {
      requestAnimationFrame(() => sidebarButtonRef.current?.focus());
    }
  }, []);

  const scheduleRefresh = useDebouncedRefresh(300, (ids, projectWide) => {
    void reloadBoard();
    const open = latest.current.taskId;
    if (open !== null && (projectWide || ids.has(open))) {
      setTick((value) => value + 1);
    }
  });

  const connection = useEventStream({
    enabled: capabilities.events !== false && board.data !== null,
    streamKey: project,
    startCursor: board.data?.cursor ?? "",
    url: (cursor) => api.eventsUrl(project, cursor),
    onEvents: scheduleRefresh,
    onReset: async () => {
      const data = await reloadBoard();
      setTick((value) => value + 1);
      return data?.cursor ?? "";
    },
  });

  const handleViewAttentionCard = (id: string) => {
    const target = board.data?.tasks.find((card) => card.task_id === id);
    if (layoutTier === "narrow" && target) {
      setNarrowColumnChoice(target.state);
    }
    setSelectedCardId(id);
    navigateTask(id);
  };

  const copyToClipboard = useCallback(
    (text: string, message: string) => {
      void navigator.clipboard?.writeText?.(text).catch(() => undefined);
      setToast({ kind: "success", text: message });
    },
    [],
  );
  const copyTaskId = useCallback((id: string) => copyToClipboard(id, t("web.copied_task_id", id)), [copyToClipboard, t]);
  const copyCommand = useCallback((cmd: string) => copyToClipboard(cmd, t("web.detail_copied_command")), [copyToClipboard, t]);

  const changeLanguage = async (next: string) => {
    try {
      await onLanguage(next);
    } catch (failure) {
      setToast({ kind: "error", text: t("web.language_failed", errorMessage(failure)) });
    }
  };

  const copySelectedTaskId = () => {
    const targetId = visibleSelectedCardId ?? taskId;
    if (!targetId) {
      return;
    }
    copyTaskId(targetId);
  };

  const focusBoardSearch = useCallback(() => {
    if (view !== "board") {
      nav.requestNavigation("board", undefined, true);
      return;
    }
    if ((layoutTier === "narrow" || layoutTier === "medium") && taskId !== null) {
      closeTaskRoute();
      setPendingSearchFocus(true);
      return;
    }
    searchInputRef.current?.focus();
  }, [view, layoutTier, taskId, nav]);

  useShortcuts({
    hasOpenModal: shortcutsOpen || actions.dialog !== null || nav.pendingLeave !== null || (sidebarCollapsed && drawerOpen),
    onBoard: view === "board",
    onNavigate: (direction) => {
      if (!board.data) {
        return;
      }
      const activeCardEl =
        document.activeElement instanceof HTMLElement ? document.activeElement.closest<HTMLElement>(".board .card-tile") : null;
      const focusedCardId = activeCardEl?.dataset.taskId ?? null;
      const currentId = visibleSelectedCardId ?? focusedCardId ?? taskId;
      if (layoutTier === "narrow") {
        if (direction === "left" || direction === "right") {
          const nextCol = stepNarrowColumn(displayedCols, activeNarrowColumn, direction);
          setNarrowColumnChoice(nextCol);
          const nextCards = groupedCards.get(nextCol) ?? [];
          const nextId = nextCards.length > 0 ? nextCards[0].task_id : null;
          setSelectedCardId(nextId);
          if (activeCardEl !== null && nextId !== null) {
            requestFocusCard(nextId);
          }
          return;
        }
        const colCards = groupedCards.get(activeNarrowColumn) ?? [];
        const nextId = moveColumnCardSelection(colCards, currentId, direction);
        if (nextId !== null) {
          setSelectedCardId(nextId);
          if (activeCardEl !== null) {
            requestFocusCard(nextId);
          }
        }
        return;
      }
      const nextId = moveBoardSelection(board.data, currentId, direction);
      if (nextId !== null) {
        setSelectedCardId(nextId);
        if (activeCardEl !== null) {
          requestFocusCard(nextId);
        }
      }
    },
    onOpenSelected: (focusedTaskId) => {
      const targetId = focusedTaskId ?? visibleSelectedCardId ?? taskId;
      if (targetId) {
        navigateTask(targetId);
      }
    },
    onFocusSearch: focusBoardSearch,
    onOpenActions: () => {
      const targetId = visibleSelectedCardId ?? taskId;
      if (!targetId) {
        return;
      }
      if (taskId !== targetId) {
        navigateTask(targetId);
      }
      requestOpenMenu(targetId);
    },
    onOpenIssues: () => {
      if (!isReadOnly) {
        nav.requestNavigation("issues");
      }
    },
    onOpenChat: () => {
      if (!isReadOnly && capabilities.chat !== false) {
        actions.openChat();
      }
    },
    onOpenOptions: () => {
      nav.requestNavigation("settings", "general");
    },
    onToggleArchived: () => {
      setIncludeArchived((value) => !value);
    },
    onRefresh: () => {
      if (view === "board") {
        refreshAll();
      } else {
        setViewRefreshTick((value) => value + 1);
      }
    },
    onCycleTheme: () => {
      onTheme(nextTheme(theme));
    },
    onCopyTaskId: copySelectedTaskId,
    onToggleHelp: () => {
      setShortcutsOpen((value) => !value);
    },
    onEscape: () => {
      if (shortcutsOpen) {
        setShortcutsOpen(false);
        return;
      }
      if (nav.pendingLeave !== null) {
        nav.cancelLeave();
        return;
      }
      if (actions.dialog !== null) {
        actions.closeDialog();
        return;
      }
      if (sidebarCollapsed && drawerOpen) {
        closeDrawer(true);
        return;
      }
      if (taskId !== null) {
        closeTaskRoute();
        return;
      }
      if (view === "issues" && issueNumber !== null) {
        closeIssueRoute();
        return;
      }
      if (view !== "board") {
        nav.requestNavigation("board");
      }
    },
  });

  const boardMoreGroups = useMemo<readonly MenuGroup[]>(
    () => [
      {
        id: "board-actions",
        items: [
          {
            id: "refresh",
            label: t("web.refresh"),
            icon: "refresh",
            onSelect: refreshAll,
          },
          {
            id: "toggle-archived",
            label: t("web.show_archived"),
            subtitle: board.data ? t("web.archived_summary", board.data.archived_count, board.data.trash_count) : undefined,
            icon: includeArchived ? "check" : "archive",
            onSelect: () => setIncludeArchived((value) => !value),
          },
        ],
      },
    ],
    [t, refreshAll, board.data, includeArchived],
  );

  const issuesMoreGroups = useMemo<readonly MenuGroup[]>(
    () =>
      isReadOnly
        ? []
        : [
            {
              id: "issues-actions",
              items: [
                {
                  id: "refresh",
                  label: t("web.refresh"),
                  icon: "refresh",
                  onSelect: () => setViewRefreshTick((value) => value + 1),
                },
              ],
            },
          ],
    [isReadOnly, t],
  );

  const repoUrl = safeExternalUrl(issueRepo?.url);
  const showNarrowSettingsBack = layoutTier === "narrow" && view === "settings" && hasExplicitSettingsSection;
  const showNarrowIssueBack = layoutTier === "narrow" && view === "issues" && issueNumber !== null && !isReadOnly;
  const headerTitle =
    view === "board"
      ? project
      : view === "issues"
        ? showNarrowIssueBack
          ? t("web.issues_detail_heading", issueNumber)
          : t("web.issues_title")
        : showNarrowSettingsBack
          ? t(`web.settings_sec_${settingsSection}`)
          : t("web.settings_title");

  const headerSummary =
    view === "board" ? (
      <>
        {board.data !== null && <span>{t("web.board_summary", boardCounts.inProgress, boardCounts.queued)}</span>}
        {board.data === null && board.loading && <span>{t("web.loading")}</span>}
        {capabilities.events !== false && (
          <>
            {(board.data !== null || board.loading) && (
              <span className="page-header-sep" aria-hidden="true">
                ·
              </span>
            )}
            <span className={`page-header-conn page-header-conn-${connection}`} role="status" aria-label={t("web.conn_label")}>
              {connection === "reconnecting" && <Icon name="warning" size={14} />}
              <span>{t(`web.conn_${connection}`)}</span>
            </span>
          </>
        )}
      </>
    ) : view === "issues" && !showNarrowIssueBack ? (
      issueRepo && !isReadOnly ? (
        <>
          <span>
            {issueRepo.owner}/{issueRepo.name}
          </span>
          {repoUrl && (
            <>
              <span className="page-header-sep" aria-hidden="true">
                ·
              </span>
              <a href={repoUrl} target="_blank" rel="noopener noreferrer" className="external-link">
                {t("web.issues_open_repo")}
              </a>
            </>
          )}
        </>
      ) : (
        <span>{t("web.issues_subtitle")}</span>
      )
    ) : undefined;

  const warnings = board.data?.warnings ?? [];
  const hasBanners = sessionLost || isReadOnly || (view === "board" && warnings.length > 0);
  const hideHeaderOnNarrowDetail = layoutTier === "narrow" && hasBoardDetail;

  useEffect(() => {
    if (pendingSearchFocus && view === "board" && !hideHeaderOnNarrowDetail) {
      setPendingSearchFocus(false);
      searchInputRef.current?.focus();
    }
  }, [pendingSearchFocus, view, hideHeaderOnNarrowDetail]);

  return (
    <div className="app">
      <Sidebar
        id={sidebarId}
        mode={sidebarCollapsed ? "drawer" : "permanent"}
        open={sidebarCollapsed && drawerOpen}
        onClose={closeDrawer}
        view={view}
        onSelectView={nav.handleSelectSidebarView}
        projects={projects}
        selectedProjectId={currentProject.id}
        onSelectProject={nav.handleProjectChange}
        readOnly={isReadOnly}
        attentionCount={attentionItems.length}
        chatEnabled={capabilities.chat !== false}
        onChat={actions.openChat}
        onShowShortcuts={() => setShortcutsOpen(true)}
      />

      <div ref={shellMainRef} className="shell-main">
        {!hideHeaderOnNarrowDetail && (
          <PageHeader
            title={headerTitle}
            summary={headerSummary}
            showSidebarButton={sidebarCollapsed}
            sidebarOpen={sidebarCollapsed && drawerOpen}
            sidebarId={sidebarId}
            sidebarButtonRef={sidebarButtonRef}
            onOpenSidebar={() => setDrawerOpen(true)}
            showBackButton={showNarrowSettingsBack || showNarrowIssueBack}
            backLabel={showNarrowIssueBack ? t("web.issues_back") : t("web.settings_back")}
            onBack={showNarrowIssueBack ? closeIssueRoute : () => nav.requestNavigation("settings", undefined)}
            showSearch={view === "board" || (view === "issues" && !isReadOnly && !showNarrowIssueBack)}
            searchValue={view === "issues" ? issueSearch : search}
            searchLabel={view === "issues" ? t("web.issues_search_label") : t("web.search_label")}
            searchPlaceholder={view === "issues" ? t("web.issues_search_placeholder") : t("web.search_placeholder")}
            searchRef={searchInputRef}
            onSearchChange={view === "issues" ? setIssueSearch : setSearch}
            moreGroups={view === "board" ? boardMoreGroups : view === "issues" ? issuesMoreGroups : undefined}
          />
        )}

        {hasBanners && (
          <div className="shell-banners">
            {sessionLost && (
              <div className="banner banner-error" role="alert">
                {t("web.session_lost")}
              </div>
            )}
            {isReadOnly && (
              <div className="banner banner-info" role="status">
                {t("web.readonly_banner", project)}
              </div>
            )}
            {view === "board" && warnings.length > 0 && (
              <ul className="banner banner-warning" aria-label={t("web.warnings_title")}>
                {warnings.map((warning) => (
                  <li key={warning}>{warning}</li>
                ))}
              </ul>
            )}
          </div>
        )}

        <main className="shell-content">
          {view === "board" && (
            <div className={taskId === null ? "workspace" : "workspace has-detail"}>
              <section className="board-area" aria-busy={board.loading}>
                {board.error !== "" && (
                  <div className="state-box" role="alert">
                    <p>{t("web.board_error", board.error)}</p>
                    <Button variant="secondary" onClick={() => void reloadBoard()}>
                      {t("web.retry")}
                    </Button>
                  </div>
                )}
                {board.data === null && board.error === "" && <BoardSkeleton />}
                {board.data !== null && (
                  <Board
                    data={board.data}
                    query={query}
                    layoutTier={layoutTier}
                    narrowColumn={activeNarrowColumn}
                    onSelectNarrowColumn={(state) => {
                      setNarrowColumnChoice(state);
                      const colCards = groupedCards.get(state) ?? [];
                      setSelectedCardId(colCards.length > 0 ? colCards[0].task_id : null);
                    }}
                    activeId={taskId}
                    selectedId={visibleSelectedCardId}
                    onSelect={setSelectedCardId}
                    attentionItems={attentionItems}
                    statuses={statusMap}
                    now={boardNow}
                    readOnly={isReadOnly}
                    focusingTaskId={actions.focusingTaskId}
                    onFocusCard={(id) => void actions.runFocus(id)}
                    onViewCard={handleViewAttentionCard}
                  />
                )}
              </section>
              {taskId !== null && (
                <TaskDetailPanel
                  api={api}
                  project={project}
                  taskId={taskId}
                  detail={detail.detail}
                  loading={detail.loading}
                  error={detail.error}
                  tick={tick}
                  now={boardNow}
                  layoutTier={layoutTier}
                  capabilities={capabilities}
                  busyAction={actions.busyAction}
                  readOnly={isReadOnly}
                  openMenuRequest={openMenuRequest}
                  onAction={actions.onAction}
                  onCopyTaskId={copyTaskId}
                  onCopyCommand={copyCommand}
                  onOpenTask={handleViewAttentionCard}
                  onFocusSearch={focusBoardSearch}
                  onRetry={() => setTick((value) => value + 1)}
                  onClose={closeTaskRoute}
                />
              )}
            </div>
          )}

          {view === "issues" && (
            <IssuesView
              api={api}
              project={project}
              readOnly={isReadOnly}
              layoutTier={layoutTier}
              selectedNumber={issueNumber}
              search={issueSearch}
              stateFilter={issueStateFilter}
              selectedLabels={issueLabels}
              knownLabels={issueKnownLabels}
              cardTitlesById={cardTitlesById}
              refreshTick={viewRefreshTick}
              onSelectIssue={(num) => {
                if (issueNumber !== num) {
                  navigateIssue(num);
                }
              }}
              onStateFilterChange={setIssueStateFilter}
              onSelectedLabelsChange={setIssueLabels}
              onClearSearch={() => setIssueSearch("")}
              onKnownLabels={mergeIssueKnownLabels}
              onRepoChange={setIssueRepo}
              onOpenTask={navigateTask}
              onToast={setToast}
              onBoardChanged={refreshAll}
            />
          )}

          {view === "settings" && (
            <SettingsView
              api={api}
              project={project}
              readOnly={isReadOnly}
              refreshTick={viewRefreshTick}
              discardTick={nav.optionsDiscardTick}
              adminDiscardTick={nav.adminDiscardTick}
              section={settingsSection}
              showSectionDetailOnNarrow={hasExplicitSettingsSection}
              onSelectSection={(nextSection) => nav.requestNavigation("settings", nextSection)}
              onShowShortcuts={() => setShortcutsOpen(true)}
              optionsControllerRef={nav.optionsControllerRef}
              onDirtyChange={nav.setOptionsDirty}
              onAdminDirtyChange={nav.setAdminDirty}
              onToast={setToast}
              theme={theme}
              onTheme={onTheme}
              language={meta.language}
              languages={meta.supported_languages}
              onLanguage={(next) => void changeLanguage(next)}
            />
          )}
        </main>
      </div>

      <Toast toast={toast} onDismiss={() => setToast(null)} />
      {shortcutsOpen && <ShortcutsModal onClose={() => setShortcutsOpen(false)} />}
      {nav.pendingLeave !== null && nav.pendingLeave.source === "options" && (
        <UnsavedChangesDialog
          busy={nav.leaveBusy}
          onSave={nav.saveOptionsAndLeave}
          onDiscard={nav.discardOptionsAndLeave}
          onKeepEditing={nav.cancelLeave}
        />
      )}
      {nav.pendingLeave !== null && nav.pendingLeave.source === "admin" && (
        <AlertDialog
          title={t("web.admin_unsaved_title")}
          description={t("web.admin_unsaved_body")}
          confirmLabel={t("web.opt_unsaved_discard")}
          cancelLabel={t("web.opt_unsaved_keep")}
          danger
          onClose={nav.cancelLeave}
          onConfirm={nav.discardAdminAndLeave}
        />
      )}
      <ActionLayer ctx={actions.ctx} dialog={actions.dialog} onClose={actions.closeDialog} />
    </div>
  );
}
