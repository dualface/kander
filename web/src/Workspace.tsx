import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import { errorMessage, type ApiClient } from "./api";
import { ActionLayer } from "./components/ActionLayer";
import type { ActionContext, DialogState } from "./components/actionContext";
import { Board, BoardSkeleton } from "./components/Board";
import type { AttentionItem } from "./components/AttentionList";
import {
  cardsByState,
  defaultNarrowColumn,
  displayedColumnStates,
  moveBoardSelection,
  moveColumnCardSelection,
  stepNarrowColumn,
} from "./components/boardModel";
import { cardStatus, type CardStatusInfo } from "./components/cardStatus";
import { parseTimestamp } from "./format";
import { IssuesView } from "./components/issues/IssuesView";
import { safeExternalUrl } from "./components/issues/safeUrl";
import type { OptionsController } from "./components/options/OptionsView";
import { UnsavedChangesDialog } from "./components/options/SaveBar";
import { isOptionSettingsSection, SettingsView } from "./components/settings/SettingsView";
import { PageHeader } from "./components/shell/PageHeader";
import { Sidebar } from "./components/shell/Sidebar";
import { ShortcutsModal } from "./components/ShortcutsModal";
import { TaskDetailPanel, type OpenMenuRequest } from "./components/TaskDetailPanel";
import { useBoard } from "./hooks/useBoard";
import { useDebounced } from "./hooks/useDebounced";
import { useDebouncedRefresh } from "./hooks/useDebouncedRefresh";
import { useEventStream } from "./hooks/useEventStream";
import {
  closeTaskRoute,
  currentHistoryIndex,
  ensureHistoryIndex,
  navigateSettings,
  navigateTask,
  navigateView,
  parseRoute,
  setHashChangeGuard,
  settingsHash,
  syncHistoryIndex,
  useAppRoute,
} from "./hooks/useHashRoute";
import { useDetailCollapsesSidebar, useLayoutTier } from "./hooks/useLayoutTier";
import { useShortcuts } from "./hooks/useShortcuts";
import { useTaskDetail } from "./hooks/useTaskDetail";
import { useI18n } from "./i18n";
import type { ActionName, Meta, ProjectEntry, ThemeChoice } from "./types";
import type { AppView, SettingsSection } from "./typesM2";
import { AlertDialog, Icon, Toast, type MenuGroup, type ToastMessage } from "./ui";

interface WorkspaceProps {
  api: ApiClient;
  meta: Meta;
  theme: ThemeChoice;
  onTheme: (theme: ThemeChoice) => void;
  onLanguage: (language: string) => Promise<void>;
  sessionLost: boolean;
}

type PendingLeaveSource = "options" | "admin";

type PendingLeave =
  | { kind: "nav"; source: PendingLeaveSource; view: AppView; section?: SettingsSection; focusSearch?: boolean }
  | { kind: "hash"; source: PendingLeaveSource; hash: string }
  | { kind: "history"; source: PendingLeaveSource; delta: number; targetIdx: number }
  | { kind: "project"; source: PendingLeaveSource; projectId: string };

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
  const [issueRepo, setIssueRepo] = useState<IssueRepoSummary | null>(null);
  const [includeArchived, setIncludeArchived] = useState(false);

  const board = useBoard(api, project, includeArchived, query);
  const route = useAppRoute();
  const { view, taskId, settingsSection, hasExplicitSettingsSection } = route;
  const layoutTier = useLayoutTier();
  const detailCollapsesSidebar = useDetailCollapsesSidebar();

  const [tick, setTick] = useState(0);
  const [viewRefreshTick, setViewRefreshTick] = useState(0);
  const [selectedCardId, setSelectedCardId] = useState<string | null>(null);
  const [pendingFocusTaskId, setPendingFocusTaskId] = useState<string | null>(null);
  const [narrowColumnChoice, setNarrowColumnChoice] = useState<string | null>(null);
  const [focusingTaskId, setFocusingTaskId] = useState<string | null>(null);
  const [openMenuRequest, setOpenMenuRequest] = useState<OpenMenuRequest | null>(null);
  const menuRequestSeqRef = useRef(0);
  const prevTaskIdRef = useRef<string | null>(taskId);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [drawerOpen, setDrawerOpen] = useState(false);
  const searchInputRef = useRef<HTMLInputElement>(null);
  const sidebarButtonRef = useRef<HTMLButtonElement>(null);
  const shellMainRef = useRef<HTMLDivElement>(null);
  const sidebarId = useId();

  const detail = useTaskDetail(api, project, view === "board" ? taskId : null, language, tick);
  const [dialog, setDialog] = useState<DialogState | null>(null);
  const [toast, setToast] = useState<ToastMessage | null>(null);
  const [busyAction, setBusyAction] = useState<ActionName | null>(null);
  const [optionsDirty, setOptionsDirty] = useState(false);
  const [optionsDiscardTick, setOptionsDiscardTick] = useState(0);
  const [adminDirty, setAdminDirty] = useState(false);
  const [adminDiscardTick, setAdminDiscardTick] = useState(0);
  const [pendingSearchFocus, setPendingSearchFocus] = useState(false);
  const [pendingLeave, setPendingLeave] = useState<PendingLeave | null>(null);
  const [leaveBusy, setLeaveBusy] = useState(false);
  const optionsControllerRef = useRef<OptionsController | null>(null);
  const layoutTierRef = useRef(layoutTier);
  const guardRef = useRef<{ source: PendingLeaveSource | null; section: SettingsSection; hash: string }>({
    source: null,
    section: "general",
    hash: settingsHash("general"),
  });
  const approvedHashRef = useRef<string | null>(null);
  const currentHistIdxRef = useRef<number>(0);
  const revertingToIdxRef = useRef<number | null>(null);
  const approvedHistoryIdxRef = useRef<number | null>(null);
  const reloadBoard = board.reload;

  const settingsDetailActive = view === "settings" && (layoutTier !== "narrow" || hasExplicitSettingsSection);
  const currentlyInOptions = settingsDetailActive && isOptionSettingsSection(settingsSection);
  const currentlyInAdmin = settingsDetailActive && (settingsSection === "agents" || settingsSection === "hooks");
  const activeGuardSource: PendingLeaveSource | null =
    optionsDirty && currentlyInOptions ? "options" : adminDirty && currentlyInAdmin ? "admin" : null;

  layoutTierRef.current = layoutTier;
  guardRef.current = {
    source: activeGuardSource,
    section: settingsSection,
    hash: currentlyInOptions || currentlyInAdmin ? window.location.hash || settingsHash(settingsSection) : guardRef.current.hash,
  };

  useEffect(() => {
    currentHistIdxRef.current = ensureHistoryIndex(currentHistIdxRef.current);
  }, [view, taskId, settingsSection, hasExplicitSettingsSection]);

  useEffect(() => {
    const onPopState = () => {
      if (revertingToIdxRef.current !== null || approvedHistoryIdxRef.current !== null) {
        return;
      }
      if (guardRef.current.source !== null && window.location.hash !== guardRef.current.hash) {
        return;
      }
      const idx = currentHistoryIndex();
      if (idx !== null) {
        currentHistIdxRef.current = idx;
        syncHistoryIndex(idx);
      }
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  useEffect(() => {
    setHashChangeGuard(() => {
      const nextHash = window.location.hash;
      const nextIdx = currentHistoryIndex();
      if (revertingToIdxRef.current !== null && nextIdx === revertingToIdxRef.current) {
        revertingToIdxRef.current = null;
        return true;
      }
      if (approvedHistoryIdxRef.current !== null && nextIdx === approvedHistoryIdxRef.current) {
        approvedHistoryIdxRef.current = null;
        return false;
      }
      if (approvedHashRef.current !== null && approvedHashRef.current === nextHash) {
        approvedHashRef.current = null;
        return false;
      }
      const guard = guardRef.current;
      if (guard.source === null) {
        return false;
      }
      const nextRoute = parseRoute(nextHash);
      const staying =
        nextRoute.view === "settings" &&
        (layoutTierRef.current !== "narrow" || nextRoute.hasExplicitSettingsSection) &&
        (guard.source === "options" ? isOptionSettingsSection(nextRoute.settingsSection) : nextRoute.settingsSection === guard.section);
      if (staying) {
        return false;
      }
      if (nextIdx !== null && currentHistIdxRef.current > 0 && nextIdx !== currentHistIdxRef.current) {
        const delta = nextIdx - currentHistIdxRef.current;
        revertingToIdxRef.current = currentHistIdxRef.current;
        window.history.go(-delta);
        setPendingLeave({ kind: "history", source: guard.source, delta, targetIdx: nextIdx });
        return true;
      }
      window.history.replaceState(window.history.state, "", guard.hash);
      setPendingLeave({ kind: "hash", source: guard.source, hash: nextHash });
      return true;
    });
    return () => setHashChangeGuard(null);
  }, []);

  const hasBoardDetail = view === "board" && taskId !== null;
  const sidebarCollapsed = layoutTier !== "wide" || (hasBoardDetail && detailCollapsesSidebar);

  useEffect(() => {
    if (!sidebarCollapsed && drawerOpen) {
      setDrawerOpen(false);
    }
  }, [sidebarCollapsed, drawerOpen]);

  useEffect(() => {
    setDrawerOpen(false);
  }, [view, taskId, settingsSection, hasExplicitSettingsSection]);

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

  const performNavigation = useCallback((nextView: AppView, nextSection?: SettingsSection) => {
    if (nextView === "settings") {
      navigateSettings(nextSection);
      return;
    }
    navigateView(nextView);
  }, []);

  const requestNavigation = useCallback(
    (nextView: AppView, nextSection?: SettingsSection, focusSearch = false) => {
      if (nextView === "issues" && isReadOnly) {
        return;
      }
      if (
        nextView === view &&
        (nextView !== "settings" ||
          ((nextSection ?? "general") === settingsSection && (nextSection !== undefined) === hasExplicitSettingsSection))
      ) {
        return;
      }
      const stayingInOptions =
        nextView === "settings" &&
        nextSection !== undefined &&
        isOptionSettingsSection(nextSection);
      if (optionsDirty && currentlyInOptions && !stayingInOptions) {
        setPendingLeave({ kind: "nav", source: "options", view: nextView, section: nextSection, focusSearch });
        return;
      }
      if (adminDirty && currentlyInAdmin) {
        setPendingLeave({ kind: "nav", source: "admin", view: nextView, section: nextSection, focusSearch });
        return;
      }
      performNavigation(nextView, nextSection);
      if (focusSearch) {
        setPendingSearchFocus(true);
      }
    },
    [view, settingsSection, hasExplicitSettingsSection, currentlyInOptions, currentlyInAdmin, isReadOnly, optionsDirty, adminDirty, performNavigation],
  );

  const handleSelectSidebarView = useCallback(
    (nextView: AppView) => {
      if (nextView === "settings") {
        requestNavigation("settings", layoutTier === "narrow" ? undefined : "general");
        return;
      }
      requestNavigation(nextView);
    },
    [layoutTier, requestNavigation],
  );

  const applyProjectChange = useCallback(
    (nextId: string) => {
      setSelectedProjectId(nextId);
      setSelectedCardId(null);
      setNarrowColumnChoice(null);
      setDialog(null);
      setIssueRepo(null);
      if (taskId !== null) {
        closeTaskRoute();
      }
    },
    [taskId],
  );

  const handleProjectChange = (nextId: string) => {
    if (nextId === selectedProjectId) {
      return;
    }
    if (optionsDirty && currentlyInOptions) {
      setPendingLeave({ kind: "project", source: "options", projectId: nextId });
      return;
    }
    applyProjectChange(nextId);
  };

  useEffect(() => {
    setNarrowColumnChoice(null);
  }, [query]);

  useEffect(() => {
    if (taskId === null || !board.data) {
      return;
    }
    const target = board.data.tasks.find((card) => card.task_id === taskId);
    if (target) {
      setNarrowColumnChoice(target.state);
    }
  }, [taskId, board.data]);

  const boardNow = useMemo(() => parseTimestamp(board.data?.observed_at) ?? new Date(), [board.data]);
  const groupedCards = useMemo(() => cardsByState(board.data?.tasks ?? []), [board.data?.tasks]);
  const displayedCols = useMemo(
    () => (board.data ? displayedColumnStates(board.data, groupedCards) : []),
    [board.data, groupedCards],
  );
  const activeNarrowColumn = useMemo(() => {
    if (narrowColumnChoice && displayedCols.includes(narrowColumnChoice)) {
      return narrowColumnChoice;
    }
    return defaultNarrowColumn(displayedCols, groupedCards);
  }, [narrowColumnChoice, displayedCols, groupedCards]);

  const visibleSelectedCardId = useMemo(() => {
    if (selectedCardId === null || !board.data) {
      return null;
    }
    if (layoutTier === "narrow") {
      const activeCards = groupedCards.get(activeNarrowColumn) ?? [];
      return activeCards.some((card) => card.task_id === selectedCardId) ? selectedCardId : null;
    }
    return displayedCols.some((state) => (groupedCards.get(state) ?? []).some((card) => card.task_id === selectedCardId))
      ? selectedCardId
      : null;
  }, [selectedCardId, board.data, layoutTier, groupedCards, activeNarrowColumn, displayedCols]);

  useEffect(() => {
    if (selectedCardId !== null && board.data !== null && visibleSelectedCardId === null) {
      setSelectedCardId(null);
    }
  }, [selectedCardId, board.data, visibleSelectedCardId]);

  const { statusMap, attentionItems } = useMemo(() => {
    const map = new Map<string, CardStatusInfo>();
    const attention: AttentionItem[] = [];
    for (const card of board.data?.tasks ?? []) {
      const info = cardStatus(card, boardNow, language);
      if (info) {
        map.set(card.task_id, info);
        if (info.needsAttention) {
          attention.push({ card, status: info });
        }
      }
    }
    return { statusMap: map, attentionItems: attention };
  }, [board.data?.tasks, boardNow, language]);

  const executePendingLeave = useCallback(
    (pending: PendingLeave) => {
      if (pending.kind === "project") {
        applyProjectChange(pending.projectId);
        return;
      }
      if (pending.kind === "history") {
        approvedHistoryIdxRef.current = pending.targetIdx;
        window.history.go(pending.delta);
        return;
      }
      if (pending.kind === "hash") {
        const targetHash = pending.hash || "#/";
        approvedHashRef.current = targetHash;
        window.location.hash = targetHash;
        return;
      }
      performNavigation(pending.view, pending.section);
      if (pending.focusSearch) {
        setPendingSearchFocus(true);
      }
    },
    [applyProjectChange, performNavigation],
  );

  const latest = useRef({ taskId, detail: detail.detail, cards: board.data?.tasks });
  useEffect(() => {
    latest.current = { taskId, detail: detail.detail, cards: board.data?.tasks };
  });

  const refreshAll = useCallback(() => {
    void reloadBoard();
    setTick((value) => value + 1);
  }, [reloadBoard]);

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

  const ctx = useMemo<ActionContext>(
    () => ({
      api,
      project,
      getRevision: (id) => {
        const current = latest.current;
        if (current.detail && current.detail.task_id === id) {
          return current.detail.revision;
        }
        return current.cards?.find((card) => card.task_id === id)?.revision ?? null;
      },
      onDone: (message) => {
        setDialog(null);
        setToast({ kind: "success", text: message });
        refreshAll();
      },
      onChanged: refreshAll,
    }),
    [api, project, refreshAll],
  );

  const runFocus = async (id: string) => {
    if (isReadOnly) {
      return;
    }
    setBusyAction("focus");
    setFocusingTaskId(id);
    try {
      const result = await api.focus(project, id);
      setToast({ kind: "success", text: result.message || t("web.focused") });
    } catch (failure) {
      setToast({ kind: "error", text: errorMessage(failure) });
    } finally {
      setBusyAction(null);
      setFocusingTaskId(null);
    }
  };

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

  const onAction = (action: ActionName) => {
    if (isReadOnly) {
      return;
    }
    const current = detail.detail;
    if (!current) {
      return;
    }
    const base = { taskId: current.task_id, title: current.title };
    switch (action) {
      case "start":
        setDialog({ kind: "start", ...base });
        break;
      case "talk":
        setDialog({ kind: "chat", draft: current.talk_prompt ?? "" });
        break;
      case "focus":
        void runFocus(current.task_id);
        break;
      case "pick":
      case "backlog":
        setDialog({ kind: action, ...base });
        break;
      case "archive":
      case "trash":
        setDialog({ kind: action, ...base, state: current.state });
        break;
    }
  };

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
      requestNavigation("board", undefined, true);
      return;
    }
    if ((layoutTier === "narrow" || layoutTier === "medium") && taskId !== null) {
      closeTaskRoute();
      setPendingSearchFocus(true);
      return;
    }
    searchInputRef.current?.focus();
  }, [view, layoutTier, taskId, requestNavigation]);

  useShortcuts({
    hasOpenModal: shortcutsOpen || dialog !== null || pendingLeave !== null || (sidebarCollapsed && drawerOpen),
    onBoard: view === "board",
    onNavigate: (direction) => {
      if (!board.data) {
        return;
      }
      if (layoutTier === "narrow") {
        if (direction === "left" || direction === "right") {
          const nextCol = stepNarrowColumn(displayedCols, activeNarrowColumn, direction);
          setNarrowColumnChoice(nextCol);
          const nextCards = groupedCards.get(nextCol) ?? [];
          setSelectedCardId(nextCards.length > 0 ? nextCards[0].task_id : null);
          return;
        }
        const colCards = groupedCards.get(activeNarrowColumn) ?? [];
        const nextId = moveColumnCardSelection(colCards, visibleSelectedCardId ?? taskId, direction);
        if (nextId !== null) {
          setSelectedCardId(nextId);
        }
        return;
      }
      const nextId = moveBoardSelection(board.data, visibleSelectedCardId ?? taskId, direction);
      if (nextId !== null) {
        setSelectedCardId(nextId);
      }
    },
    onOpenSelected: () => {
      const targetId = visibleSelectedCardId ?? taskId;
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
      menuRequestSeqRef.current += 1;
      setOpenMenuRequest({ taskId: targetId, tick: menuRequestSeqRef.current });
    },
    onOpenIssues: () => {
      if (!isReadOnly) {
        requestNavigation("issues");
      }
    },
    onOpenChat: () => {
      if (!isReadOnly && capabilities.chat !== false) {
        setDialog({ kind: "chat", draft: "" });
      }
    },
    onOpenOptions: () => {
      requestNavigation("settings", "general");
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
      if (pendingLeave !== null) {
        if (!leaveBusy) {
          setPendingLeave(null);
        }
        return;
      }
      if (dialog !== null) {
        setDialog(null);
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
      if (view !== "board") {
        requestNavigation("board");
      }
    },
  });

  const boardCounts = useMemo(() => {
    const tasks = board.data?.tasks ?? [];
    let inProgress = 0;
    let queued = 0;
    for (const card of tasks) {
      if (card.state === "working" || card.state === "review") {
        inProgress += 1;
      } else if ((card.state === "backlog" || card.state === "todo") && card.flow?.status === "active") {
        queued += 1;
      }
    }
    return { inProgress, queued };
  }, [board.data?.tasks]);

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
  const headerTitle =
    view === "board"
      ? project
      : view === "issues"
        ? t("web.issues_title")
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
    ) : view === "issues" ? (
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

  const focusBoardCard = (id: string): boolean => {
    const found = Array.from(document.querySelectorAll<HTMLElement>(".board [data-task-id]")).find((el) => el.dataset.taskId === id);
    if (!found) return false;
    found.scrollIntoView?.({ block: "nearest", inline: "nearest" });
    found.focus();
    return true;
  };

  useEffect(() => {
    const prev = prevTaskIdRef.current;
    prevTaskIdRef.current = taskId;
    if (taskId === null) setOpenMenuRequest(null);
    else if (prev !== taskId) {
      setSelectedCardId(taskId);
      setPendingFocusTaskId(null);
    }
    if (view !== "board" || pendingSearchFocus || prev === null || taskId !== null || focusBoardCard(prev)) return;
    const card = board.data?.tasks.find((item) => item.task_id === prev);
    if (card && displayedCols.includes(card.state)) {
      if (layoutTier === "narrow" && activeNarrowColumn !== card.state) setNarrowColumnChoice(card.state);
      setSelectedCardId(prev);
      setPendingFocusTaskId(prev);
    }
  }, [view, taskId, pendingSearchFocus, board.data, displayedCols, layoutTier, activeNarrowColumn]);

  useEffect(() => {
    if (pendingFocusTaskId === null) return;
    if (view !== "board" || taskId !== null || pendingSearchFocus || focusBoardCard(pendingFocusTaskId) || (board.data && !board.data.tasks.some((item) => item.task_id === pendingFocusTaskId))) {
      setPendingFocusTaskId(null);
    }
  }, [pendingFocusTaskId, view, taskId, pendingSearchFocus, board.data, selectedCardId, activeNarrowColumn]);

  return (
    <div className="app">
      <Sidebar
        id={sidebarId}
        mode={sidebarCollapsed ? "drawer" : "permanent"}
        open={sidebarCollapsed && drawerOpen}
        onClose={closeDrawer}
        view={view}
        onSelectView={handleSelectSidebarView}
        projects={projects}
        selectedProjectId={currentProject.id}
        onSelectProject={handleProjectChange}
        readOnly={isReadOnly}
        attentionCount={attentionItems.length}
        chatEnabled={capabilities.chat !== false}
        onChat={() => {
          if (!isReadOnly) {
            setDialog({ kind: "chat", draft: "" });
          }
        }}
        onShowShortcuts={() => setShortcutsOpen(true)}
      />

      <div ref={shellMainRef} className="shell-main">
        {!hideHeaderOnNarrowDetail && (
          <PageHeader
            title={headerTitle} summary={headerSummary} showSidebarButton={sidebarCollapsed}
            sidebarOpen={sidebarCollapsed && drawerOpen} sidebarId={sidebarId} sidebarButtonRef={sidebarButtonRef}
            onOpenSidebar={() => setDrawerOpen(true)} showBackButton={showNarrowSettingsBack}
            backLabel={t("web.settings_back")} onBack={() => requestNavigation("settings", undefined)}
            showSearch={view === "board" || (view === "issues" && !isReadOnly)}
            searchValue={view === "issues" ? issueSearch : search}
            searchLabel={view === "issues" ? t("web.issues_search_label") : t("web.search_label")}
            searchPlaceholder={view === "issues" ? t("web.issues_search_placeholder") : t("web.search_placeholder")}
            searchRef={searchInputRef} onSearchChange={view === "issues" ? setIssueSearch : setSearch}
            moreGroups={view === "board" ? boardMoreGroups : view === "issues" ? issuesMoreGroups : undefined}
          />
        )}

        {hasBanners && (
          <div className="shell-banners">
            {sessionLost && <div className="banner banner-error" role="alert">{t("web.session_lost")}</div>}
            {isReadOnly && <div className="banner banner-info" role="status">{t("web.readonly_banner", project)}</div>}
            {view === "board" && warnings.length > 0 && (
              <ul className="banner banner-warning" aria-label={t("web.warnings_title")}>
                {warnings.map((warning) => <li key={warning}>{warning}</li>)}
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
                    <button type="button" className="button" onClick={() => void reloadBoard()}>{t("web.retry")}</button>
                  </div>
                )}
                {board.data === null && board.error === "" && <BoardSkeleton />}
                {board.data !== null && (
                  <Board
                    data={board.data} query={query} layoutTier={layoutTier} narrowColumn={activeNarrowColumn}
                    onSelectNarrowColumn={(state) => {
                      setNarrowColumnChoice(state);
                      const colCards = groupedCards.get(state) ?? [];
                      setSelectedCardId(colCards.length > 0 ? colCards[0].task_id : null);
                    }}
                    activeId={taskId} selectedId={visibleSelectedCardId} onSelect={setSelectedCardId}
                    attentionItems={attentionItems} statuses={statusMap} now={boardNow} readOnly={isReadOnly}
                    focusingTaskId={focusingTaskId} onFocusCard={(id) => void runFocus(id)} onViewCard={handleViewAttentionCard}
                  />
                )}
              </section>
              {taskId !== null && (
                <TaskDetailPanel
                  api={api} project={project} taskId={taskId} detail={detail.detail} loading={detail.loading}
                  error={detail.error} tick={tick} now={boardNow} layoutTier={layoutTier} capabilities={capabilities}
                  busyAction={busyAction} readOnly={isReadOnly} openMenuRequest={openMenuRequest} onAction={onAction}
                  onCopyTaskId={copyTaskId} onCopyCommand={copyCommand} onOpenTask={handleViewAttentionCard}
                  onFocusSearch={focusBoardSearch} onRetry={() => setTick((value) => value + 1)} onClose={closeTaskRoute}
                />
              )}
            </div>
          )}

          {view === "issues" && (
            <IssuesView
              api={api} project={project} readOnly={isReadOnly} search={issueSearch} refreshTick={viewRefreshTick}
              onRepoChange={setIssueRepo} onToast={setToast} onBoardChanged={refreshAll}
            />
          )}

          {view === "settings" && (
            <SettingsView
              api={api} project={project} readOnly={isReadOnly} refreshTick={viewRefreshTick}
              discardTick={optionsDiscardTick} adminDiscardTick={adminDiscardTick} section={settingsSection}
              showSectionDetailOnNarrow={hasExplicitSettingsSection}
              onSelectSection={(nextSection) => requestNavigation("settings", nextSection)}
              onShowShortcuts={() => setShortcutsOpen(true)} optionsControllerRef={optionsControllerRef}
              onDirtyChange={setOptionsDirty} onAdminDirtyChange={setAdminDirty} onToast={setToast}
              theme={theme} onTheme={onTheme}
              language={meta.language}
              languages={meta.supported_languages}
              onLanguage={(next) => void changeLanguage(next)}
            />
          )}
        </main>
      </div>

      <Toast toast={toast} onDismiss={() => setToast(null)} />
      {shortcutsOpen && <ShortcutsModal onClose={() => setShortcutsOpen(false)} />}
      {pendingLeave !== null && pendingLeave.source === "options" && (
        <UnsavedChangesDialog
          busy={leaveBusy}
          onSave={async () => {
            const next = pendingLeave;
            setLeaveBusy(true);
            const ok = (await optionsControllerRef.current?.save()) ?? false;
            setLeaveBusy(false);
            setPendingLeave(null);
            if (ok) {
              guardRef.current = { ...guardRef.current, source: null };
              setOptionsDirty(false);
              executePendingLeave(next);
            }
          }}
          onDiscard={() => {
            const next = pendingLeave;
            setPendingLeave(null);
            guardRef.current = { ...guardRef.current, source: null };
            setOptionsDirty(false);
            setOptionsDiscardTick((value) => value + 1);
            optionsControllerRef.current?.discard();
            executePendingLeave(next);
          }}
          onKeepEditing={() => setPendingLeave(null)}
        />
      )}
      {pendingLeave !== null && pendingLeave.source === "admin" && (
        <AlertDialog
          title={t("web.admin_unsaved_title")}
          description={t("web.admin_unsaved_body")}
          confirmLabel={t("web.opt_unsaved_discard")}
          cancelLabel={t("web.opt_unsaved_keep")}
          danger
          onClose={() => setPendingLeave(null)}
          onConfirm={() => {
            const next = pendingLeave;
            setPendingLeave(null);
            guardRef.current = { ...guardRef.current, source: null };
            setAdminDirty(false);
            setAdminDiscardTick((value) => value + 1);
            executePendingLeave(next);
          }}
        />
      )}
      <ActionLayer ctx={ctx} dialog={dialog} onClose={() => setDialog(null)} />
    </div>
  );
}
