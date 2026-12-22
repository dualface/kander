import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { AttentionItem } from "../components/AttentionList";
import { cardsByState, defaultNarrowColumn, displayedColumnStates } from "../components/boardModel";
import { cardStatus, type CardStatusInfo } from "../components/cardStatus";
import type { OpenMenuRequest } from "../components/TaskDetailPanel";
import { parseTimestamp } from "../format";
import type { BoardResponse } from "../types";
import type { AppView } from "../typesSettings";
import type { LayoutTier } from "./useLayoutTier";

interface UseBoardViewStateArgs {
  boardData: BoardResponse | null;
  query: string;
  view: AppView;
  taskId: string | null;
  layoutTier: LayoutTier;
  language: string;
  pendingSearchFocus: boolean;
  onFocusSearchFallback: () => void;
}

function focusBoardCard(id: string): boolean {
  const found = Array.from(document.querySelectorAll<HTMLElement>(".board [data-task-id]")).find((el) => el.dataset.taskId === id);
  if (!found) {
    return false;
  }
  found.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  found.focus();
  return true;
}

function focusFirstVisibleBoardCard(): string | null {
  const first = document.querySelector<HTMLElement>(".board [data-task-id]");
  if (!first) {
    return null;
  }
  first.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  first.focus();
  return first.dataset.taskId ?? null;
}

export function useBoardViewState({
  boardData,
  query,
  view,
  taskId,
  layoutTier,
  language,
  pendingSearchFocus,
  onFocusSearchFallback,
}: UseBoardViewStateArgs) {
  const [selectedCardId, setSelectedCardId] = useState<string | null>(null);
  const [pendingFocusTaskId, setPendingFocusTaskId] = useState<string | null>(null);
  const [narrowColumnChoice, setNarrowColumnChoice] = useState<string | null>(null);
  const [openMenuRequest, setOpenMenuRequest] = useState<OpenMenuRequest | null>(null);
  const menuRequestSeqRef = useRef(0);
  const prevTaskIdRef = useRef<string | null>(taskId);
  const onFocusSearchFallbackRef = useRef(onFocusSearchFallback);
  onFocusSearchFallbackRef.current = onFocusSearchFallback;

  useEffect(() => {
    setNarrowColumnChoice(null);
  }, [query]);

  useEffect(() => {
    if (taskId === null || !boardData) {
      return;
    }
    const target = boardData.tasks.find((card) => card.task_id === taskId);
    if (target) {
      setNarrowColumnChoice(target.state);
    }
  }, [taskId, boardData]);

  const boardNow = useMemo(() => parseTimestamp(boardData?.observed_at) ?? new Date(), [boardData]);
  const groupedCards = useMemo(() => cardsByState(boardData?.tasks ?? []), [boardData?.tasks]);
  const displayedCols = useMemo(
    () => (boardData ? displayedColumnStates(boardData, groupedCards) : []),
    [boardData, groupedCards],
  );
  const activeNarrowColumn = useMemo(() => {
    if (narrowColumnChoice && displayedCols.includes(narrowColumnChoice)) {
      return narrowColumnChoice;
    }
    return defaultNarrowColumn(displayedCols, groupedCards);
  }, [narrowColumnChoice, displayedCols, groupedCards]);

  const visibleSelectedCardId = useMemo(() => {
    if (selectedCardId === null || !boardData) {
      return null;
    }
    if (layoutTier === "narrow") {
      const activeCards = groupedCards.get(activeNarrowColumn) ?? [];
      return activeCards.some((card) => card.task_id === selectedCardId) ? selectedCardId : null;
    }
    return displayedCols.some((state) => (groupedCards.get(state) ?? []).some((card) => card.task_id === selectedCardId))
      ? selectedCardId
      : null;
  }, [selectedCardId, boardData, layoutTier, groupedCards, activeNarrowColumn, displayedCols]);

  useEffect(() => {
    if (selectedCardId !== null && boardData !== null && visibleSelectedCardId === null) {
      setSelectedCardId(null);
    }
  }, [selectedCardId, boardData, visibleSelectedCardId]);

  const { statusMap, attentionItems } = useMemo(() => {
    const map = new Map<string, CardStatusInfo>();
    const attention: AttentionItem[] = [];
    for (const card of boardData?.tasks ?? []) {
      const info = cardStatus(card, boardNow, language);
      if (info) {
        map.set(card.task_id, info);
        if (info.needsAttention) {
          attention.push({ card, status: info });
        }
      }
    }
    return { statusMap: map, attentionItems: attention };
  }, [boardData?.tasks, boardNow, language]);

  const boardCounts = useMemo(() => {
    const tasks = boardData?.tasks ?? [];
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
  }, [boardData?.tasks]);

  useEffect(() => {
    const prev = prevTaskIdRef.current;
    prevTaskIdRef.current = taskId;
    if (taskId === null) {
      setOpenMenuRequest(null);
    } else if (prev !== taskId) {
      setSelectedCardId(taskId);
      setPendingFocusTaskId(null);
    }
    if (view !== "board" || pendingSearchFocus || prev === null || taskId !== null || focusBoardCard(prev)) {
      return;
    }
    const card = boardData?.tasks.find((item) => item.task_id === prev);
    if (card && displayedCols.includes(card.state)) {
      if (layoutTier === "narrow" && activeNarrowColumn !== card.state) {
        setNarrowColumnChoice(card.state);
      }
      setSelectedCardId(prev);
      setPendingFocusTaskId(prev);
      return;
    }
    const fallbackId = focusFirstVisibleBoardCard();
    if (fallbackId !== null) {
      setSelectedCardId(fallbackId);
    } else {
      onFocusSearchFallbackRef.current();
    }
  }, [view, taskId, pendingSearchFocus, boardData, displayedCols, layoutTier, activeNarrowColumn]);

  useEffect(() => {
    if (pendingFocusTaskId === null) {
      return;
    }
    if (view !== "board" || taskId !== null || pendingSearchFocus || focusBoardCard(pendingFocusTaskId)) {
      setPendingFocusTaskId(null);
      return;
    }
    const card = boardData?.tasks.find((item) => item.task_id === pendingFocusTaskId);
    if (boardData && (!card || !displayedCols.includes(card.state))) {
      const fallbackId = focusFirstVisibleBoardCard();
      if (fallbackId !== null) {
        setSelectedCardId(fallbackId);
      } else {
        onFocusSearchFallbackRef.current();
      }
      setPendingFocusTaskId(null);
    }
  }, [pendingFocusTaskId, view, taskId, pendingSearchFocus, boardData, displayedCols, selectedCardId, activeNarrowColumn]);

  const requestFocusCard = useCallback((targetId: string) => {
    if (!focusBoardCard(targetId)) {
      setPendingFocusTaskId(targetId);
    }
  }, []);

  const requestOpenMenu = useCallback((targetId: string) => {
    menuRequestSeqRef.current += 1;
    setOpenMenuRequest({ taskId: targetId, tick: menuRequestSeqRef.current });
  }, []);

  const resetForProject = useCallback(() => {
    setSelectedCardId(null);
    setNarrowColumnChoice(null);
  }, []);

  return {
    boardNow,
    groupedCards,
    displayedCols,
    activeNarrowColumn,
    selectedCardId,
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
  };
}
