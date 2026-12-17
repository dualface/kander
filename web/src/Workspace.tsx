import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { errorMessage, type ApiClient } from "./api";
import { ActionLayer } from "./components/ActionLayer";
import type { ActionContext, DialogState } from "./components/actionContext";
import { AgentsView } from "./components/agents/AgentsView";
import { Board } from "./components/Board";
import { allGroupKeys, moveBoardSelection } from "./components/boardModel";
import { Dialog } from "./components/Dialog";
import { DoctorView } from "./components/doctor/DoctorView";
import { HooksView } from "./components/hooks/HooksView";
import { IssuesView } from "./components/issues/IssuesView";
import { OptionsView } from "./components/options/OptionsView";
import { ShortcutsModal } from "./components/ShortcutsModal";
import { TaskDetailPanel } from "./components/TaskDetailPanel";
import { Toast, type ToastMessage } from "./components/Toast";
import { Toolbar } from "./components/Toolbar";
import { useBoard } from "./hooks/useBoard";
import { useDebounced } from "./hooks/useDebounced";
import { useDebouncedRefresh } from "./hooks/useDebouncedRefresh";
import { useEventStream } from "./hooks/useEventStream";
import { closeTaskRoute, navigateTask, navigateView, useAppView, useTaskRoute } from "./hooks/useHashRoute";
import { useShortcuts } from "./hooks/useShortcuts";
import { useTaskDetail } from "./hooks/useTaskDetail";
import { useI18n } from "./i18n";
import type { ActionName, Meta, ProjectEntry, ThemeChoice } from "./types";
import type { AppView } from "./typesM2";

interface WorkspaceProps {
  api: ApiClient;
  meta: Meta;
  theme: ThemeChoice;
  onTheme: (theme: ThemeChoice) => void;
  onLanguage: (language: string) => Promise<void>;
  sessionLost: boolean;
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
  const [includeArchived, setIncludeArchived] = useState(false);
  const board = useBoard(api, project, includeArchived, query);
  const view = useAppView();
  const taskId = useTaskRoute();
  const [tick, setTick] = useState(0);
  const [viewRefreshTick, setViewRefreshTick] = useState(0);
  const [selectedCardId, setSelectedCardId] = useState<string | null>(null);
  const [folded, setFolded] = useState<ReadonlySet<string>>(new Set());
  const [focusActionsTick, setFocusActionsTick] = useState(0);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const searchInputRef = useRef<HTMLInputElement>(null);
  const detail = useTaskDetail(api, project, view === "board" ? taskId : null, language, tick);
  const [dialog, setDialog] = useState<DialogState | null>(null);
  const [toast, setToast] = useState<ToastMessage | null>(null);
  const [busyAction, setBusyAction] = useState<ActionName | null>(null);
  const [optionsDirty, setOptionsDirty] = useState(false);
  const [pendingView, setPendingView] = useState<AppView | null>(null);
  const reloadBoard = board.reload;

  const requestViewChange = useCallback(
    (next: AppView) => {
      if (next === view) {
        return;
      }
      if (next === "issues" && isReadOnly) {
        return;
      }
      if (view === "options" && optionsDirty) {
        setPendingView(next);
        return;
      }
      navigateView(next);
    },
    [view, isReadOnly, optionsDirty],
  );

  const handleProjectChange = (nextId: string) => {
    if (nextId === selectedProjectId) {
      return;
    }
    setSelectedProjectId(nextId);
    setSelectedCardId(null);
    setFolded(new Set());
    setDialog(null);
    if (taskId !== null) {
      closeTaskRoute();
    }
  };

  const toggleGroup = useCallback((key: string) => {
    setFolded((current) => {
      const next = new Set(current);
      if (next.has(key)) {
        next.delete(key);
      } else {
        next.add(key);
      }
      return next;
    });
  }, []);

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
    try {
      const result = await api.focus(project, id);
      setToast({ kind: "success", text: result.message || t("web.focused") });
    } catch (failure) {
      setToast({ kind: "error", text: errorMessage(failure) });
    } finally {
      setBusyAction(null);
    }
  };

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

  const toggleFoldShortcut = () => {
    if (!board.data) {
      return;
    }
    const targetId = selectedCardId ?? taskId;
    const card = targetId ? board.data.tasks.find((item) => item.task_id === targetId) : undefined;
    if (card && card.task_group) {
      toggleGroup(`${card.state}|${card.task_group}`);
      return;
    }
    const allKeys = allGroupKeys(board.data);
    if (allKeys.length === 0) {
      return;
    }
    setFolded((current) => {
      const allFolded = allKeys.every((key) => current.has(key));
      return allFolded ? new Set() : new Set(allKeys);
    });
  };

  const copySelectedTaskId = () => {
    const targetId = selectedCardId ?? taskId;
    if (!targetId) {
      return;
    }
    if (navigator.clipboard?.writeText) {
      void navigator.clipboard.writeText(targetId).catch(() => undefined);
    }
    setToast({ kind: "success", text: t("web.copied_task_id", targetId) });
  };

  useShortcuts({
    hasOpenModal: shortcutsOpen || dialog !== null || pendingView !== null,
    onBoard: view === "board",
    onNavigate: (direction) => {
      if (!board.data) {
        return;
      }
      const nextId = moveBoardSelection(board.data, folded, selectedCardId ?? taskId, direction);
      if (nextId !== null) {
        setSelectedCardId(nextId);
      }
    },
    onOpenSelected: () => {
      const targetId = selectedCardId ?? taskId;
      if (targetId) {
        navigateTask(targetId);
      }
    },
    onFocusSearch: () => {
      if (view !== "board") {
        requestViewChange("board");
        requestAnimationFrame(() => searchInputRef.current?.focus());
      } else {
        searchInputRef.current?.focus();
      }
    },
    onOpenActions: () => {
      const targetId = selectedCardId ?? taskId;
      if (!targetId || isReadOnly) {
        return;
      }
      if (taskId !== targetId) {
        navigateTask(targetId);
      }
      setFocusActionsTick((value) => value + 1);
    },
    onOpenIssues: () => {
      if (!isReadOnly) {
        requestViewChange("issues");
      }
    },
    onOpenChat: () => {
      if (!isReadOnly && capabilities.chat !== false) {
        setDialog({ kind: "chat", draft: "" });
      }
    },
    onOpenOptions: () => {
      requestViewChange("options");
    },
    onToggleArchived: () => {
      setIncludeArchived((value) => !value);
    },
    onToggleFold: toggleFoldShortcut,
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
      if (pendingView !== null) {
        setPendingView(null);
        return;
      }
      if (dialog !== null) {
        setDialog(null);
        return;
      }
      if (taskId !== null) {
        closeTaskRoute();
        return;
      }
      if (view !== "board") {
        requestViewChange("board");
      }
    },
  });

  const warnings = board.data?.warnings ?? [];
  return (
    <div className="app">
      <Toolbar
        project={project}
        projects={projects}
        selectedProjectId={currentProject.id}
        onProjectChange={handleProjectChange}
        readOnly={isReadOnly}
        view={view}
        onView={requestViewChange}
        search={search}
        onSearch={setSearch}
        searchRef={searchInputRef}
        includeArchived={includeArchived}
        onIncludeArchived={setIncludeArchived}
        board={board.data}
        loading={board.loading}
        connection={capabilities.events === false ? null : connection}
        chatEnabled={capabilities.chat !== false}
        onChat={() => {
          if (!isReadOnly) {
            setDialog({ kind: "chat", draft: "" });
          }
        }}
        onShowShortcuts={() => setShortcutsOpen(true)}
        theme={theme}
        onTheme={onTheme}
        language={meta.language}
        languages={meta.supported_languages}
        onLanguage={(next) => void changeLanguage(next)}
      />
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
      <Toast toast={toast} onDismiss={() => setToast(null)} />
      {view === "board" && (
        <main className={taskId === null ? "workspace" : "workspace has-detail"}>
          <section className="board-area" aria-busy={board.loading}>
            {board.error !== "" && (
              <div className="state-box" role="alert">
                <p>{t("web.board_error", board.error)}</p>
                <button type="button" className="button" onClick={() => void reloadBoard()}>
                  {t("web.retry")}
                </button>
              </div>
            )}
            {board.data === null && board.error === "" && <p className="muted state-box">{t("web.board_loading")}</p>}
            {board.data !== null && (
              <Board
                data={board.data}
                query={query}
                activeId={taskId}
                selectedId={selectedCardId}
                folded={folded}
                onSelect={setSelectedCardId}
                onToggleGroup={toggleGroup}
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
              capabilities={capabilities}
              busyAction={busyAction}
              readOnly={isReadOnly}
              focusActionsTick={focusActionsTick}
              onAction={onAction}
              onRetry={() => setTick((value) => value + 1)}
              onClose={closeTaskRoute}
            />
          )}
        </main>
      )}
      {view === "issues" && (
        <IssuesView api={api} project={project} readOnly={isReadOnly} refreshTick={viewRefreshTick} onToast={setToast} onBoardChanged={refreshAll} />
      )}
      {view === "options" && (
        <OptionsView api={api} project={project} readOnly={isReadOnly} refreshTick={viewRefreshTick} onDirtyChange={setOptionsDirty} onToast={setToast} />
      )}
      {view === "doctor" && <DoctorView api={api} />}
      {view === "agents" && <AgentsView api={api} onToast={setToast} />}
      {view === "hooks" && <HooksView api={api} onToast={setToast} />}
      {shortcutsOpen && <ShortcutsModal onClose={() => setShortcutsOpen(false)} />}
      {pendingView !== null && (
        <Dialog
          title={t("web.opt_unsaved_title")}
          submitLabel={t("web.opt_discard_switch")}
          onClose={() => setPendingView(null)}
          onSubmit={() => {
            const next = pendingView;
            setPendingView(null);
            setOptionsDirty(false);
            navigateView(next);
          }}
        >
          <p>{t("web.opt_unsaved_body")}</p>
        </Dialog>
      )}
      <ActionLayer ctx={ctx} dialog={dialog} onClose={() => setDialog(null)} />
    </div>
  );
}
