import { useCallback, useMemo, useRef, useState } from "react";
import { ApiError, errorMessage, type ApiClient } from "../api";
import type { ActionContext, DialogState } from "../components/actionContext";
import { formatActionError } from "../components/actionError";
import { useI18n } from "../i18n";
import type { ActionName, Card, TaskDetail } from "../types";
import type { ToastMessage } from "../ui";

interface LatestBoardRef {
  taskId: string | null;
  detail: TaskDetail | null;
  cards: Card[] | undefined;
}

interface UseTaskActionsArgs {
  api: ApiClient;
  project: string;
  isReadOnly: boolean;
  latestRef: React.MutableRefObject<LatestBoardRef>;
  refreshAll: () => void;
  setToast: (toast: ToastMessage | null) => void;
}

export function useTaskActions({
  api,
  project,
  isReadOnly,
  latestRef,
  refreshAll,
  setToast,
}: UseTaskActionsArgs) {
  const { t } = useI18n();
  const [dialog, setDialog] = useState<DialogState | null>(null);
  const [busyAction, setBusyAction] = useState<ActionName | null>(null);
  const [focusingTaskId, setFocusingTaskId] = useState<string | null>(null);
  const movingRef = useRef(false);
  const chatDraftsRef = useRef<Map<string, string>>(new Map());

  const getTaskRevision = useCallback(
    (id: string): number | null => {
      const current = latestRef.current;
      if (current.detail && current.detail.task_id === id) {
        return current.detail.revision;
      }
      return current.cards?.find((card) => card.task_id === id)?.revision ?? null;
    },
    [latestRef],
  );

  const runUndoMove = useCallback(
    async (targetProject: string, id: string, reverseAction: "pick" | "backlog", expectedRevision: number) => {
      if (isReadOnly || movingRef.current) {
        return;
      }
      movingRef.current = true;
      setBusyAction(reverseAction);
      try {
        await api.move(targetProject, id, { action: reverseAction, expected_revision: expectedRevision });
        setToast({
          kind: "success",
          text: reverseAction === "pick" ? t("web.undone_to_todo") : t("web.undone_to_backlog"),
        });
        refreshAll();
      } catch (failure) {
        setToast({ kind: "error", text: t("web.undo_failed", errorMessage(failure)) });
        if (failure instanceof ApiError && failure.code === "revision_conflict") {
          refreshAll();
        }
      } finally {
        movingRef.current = false;
        setBusyAction(null);
      }
    },
    [api, isReadOnly, refreshAll, setToast, t],
  );

  const handleMoveSuccess = useCallback(
    (id: string, action: "pick" | "backlog", newRevision: number, allowUndo = true) => {
      const reverseAction: "pick" | "backlog" = action === "pick" ? "backlog" : "pick";
      const targetProject = project;
      setDialog(null);
      setToast({
        kind: "success",
        text: action === "pick" ? t("web.moved_to_todo") : t("web.moved_to_backlog"),
        ...(allowUndo
          ? {
              action: {
                label: t("web.undo"),
                onClick: () => void runUndoMove(targetProject, id, reverseAction, newRevision),
              },
            }
          : {}),
      });
      refreshAll();
    },
    [project, refreshAll, runUndoMove, setToast, t],
  );

  const runDirectMove = useCallback(
    async (id: string, action: "pick" | "backlog") => {
      if (isReadOnly || movingRef.current) {
        return;
      }
      const revision = getTaskRevision(id);
      if (revision === null) {
        setToast({ kind: "error", text: t("web.task_unknown") });
        return;
      }
      movingRef.current = true;
      setBusyAction(action);
      try {
        const moved = await api.move(project, id, { action, expected_revision: revision });
        handleMoveSuccess(id, action, moved.revision);
      } catch (failure) {
        setToast({ kind: "error", text: formatActionError(failure, t) });
        if (failure instanceof ApiError && failure.code === "revision_conflict") {
          refreshAll();
        }
      } finally {
        movingRef.current = false;
        setBusyAction(null);
      }
    },
    [api, getTaskRevision, handleMoveSuccess, isReadOnly, project, refreshAll, setToast, t],
  );

  const getChatDraft = useCallback((projectName: string): string => chatDraftsRef.current.get(projectName) ?? "", []);

  const setChatDraft = useCallback((projectName: string, nextDraft: string) => {
    if (nextDraft === "") {
      chatDraftsRef.current.delete(projectName);
    } else {
      chatDraftsRef.current.set(projectName, nextDraft);
    }
  }, []);

  const clearChatDraft = useCallback((projectName: string) => {
    chatDraftsRef.current.delete(projectName);
  }, []);

  const ctx = useMemo<ActionContext>(
    () => ({
      api,
      project,
      getRevision: getTaskRevision,
      onDone: (message) => {
        setDialog(null);
        setToast({ kind: "success", text: message });
        refreshAll();
      },
      onChanged: refreshAll,
      onMoveSuccess: handleMoveSuccess,
      getChatDraft,
      setChatDraft,
      clearChatDraft,
    }),
    [api, project, getTaskRevision, setToast, refreshAll, handleMoveSuccess, getChatDraft, setChatDraft, clearChatDraft],
  );

  const runFocus = useCallback(
    async (id: string) => {
      if (isReadOnly) {
        return;
      }
      setBusyAction("focus");
      setFocusingTaskId(id);
      try {
        const result = await api.focus(project, id);
        setToast({ kind: "success", text: result.message || t("web.focused") });
      } catch (failure) {
        setToast({ kind: "error", text: formatActionError(failure, t) });
      } finally {
        setBusyAction(null);
        setFocusingTaskId(null);
      }
    },
    [api, isReadOnly, project, setToast, t],
  );

  const onAction = useCallback(
    (action: ActionName) => {
      if (isReadOnly) {
        return;
      }
      const current = latestRef.current.detail;
      if (!current) {
        return;
      }
      const base = { taskId: current.task_id, title: current.title };
      switch (action) {
        case "start":
          setToast(null);
          setDialog({ kind: "start", ...base, state: current.state });
          break;
        case "talk":
          setToast(null);
          setDialog({ kind: "chat", talkPrompt: current.talk_prompt ?? "" });
          break;
        case "focus":
          void runFocus(current.task_id);
          break;
        case "pick":
          void runDirectMove(current.task_id, "pick");
          break;
        case "backlog": {
          const activeFlow = current.flow?.status === "active";
          const isRequest = Boolean(current.request);
          if (activeFlow || isRequest) {
            setToast(null);
            setDialog({ kind: "confirm_backlog", ...base, activeFlow, host: current.flow?.host, isRequest });
          } else {
            void runDirectMove(current.task_id, "backlog");
          }
          break;
        }
        case "archive":
        case "trash":
          setToast(null);
          setDialog({ kind: action, ...base, state: current.state });
          break;
      }
    },
    [isReadOnly, latestRef, runDirectMove, runFocus, setToast],
  );

  const openChat = useCallback(() => {
    if (!isReadOnly) {
      setToast(null);
      setDialog({ kind: "chat" });
    }
  }, [isReadOnly, setToast]);

  const closeDialog = useCallback(() => {
    setDialog(null);
  }, []);

  return {
    ctx,
    dialog,
    busyAction,
    focusingTaskId,
    runFocus,
    onAction,
    openChat,
    closeDialog,
  };
}
