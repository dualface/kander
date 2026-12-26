import { useEffect, useLayoutEffect, useRef } from "react";
import type { NavDirection } from "../components/boardModel";
import { hasOpenOverlay } from "../ui/overlay";

export interface ShortcutHandlers {
  hasOpenModal: boolean;
  onBoard: boolean;
  onNavigate: (direction: NavDirection) => void;
  onOpenSelected: (focusedTaskId?: string) => void;
  onFocusSearch: () => void;
  onOpenActions: () => void;
  onOpenIssues: () => void;
  onOpenChat: () => void;
  onOpenOptions: () => void;
  onToggleArchived: () => void;
  onRefresh: () => void;
  onCycleTheme: () => void;
  onCopyTaskId: () => void;
  onToggleHelp: () => void;
  onEscape: () => void;
}

export function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) {
    return false;
  }
  const attr = target.getAttribute("contenteditable");
  if (target.isContentEditable || attr === "" || attr === "true" || target.closest('[contenteditable=""], [contenteditable="true"]') !== null) {
    return true;
  }
  const tag = target.tagName;
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT";
}

export function useShortcuts(handlers: ShortcutHandlers): void {
  const latest = useRef(handlers);
  useLayoutEffect(() => {
    latest.current = handlers;
  });

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.isComposing || event.keyCode === 229) {
        return;
      }
      if (event.ctrlKey || event.metaKey || event.altKey) {
        return;
      }
      const current = latest.current;
      if (event.key === "Escape") {
        event.preventDefault();
        current.onEscape();
        return;
      }
      if (isEditableTarget(event.target)) {
        return;
      }
      if (current.hasOpenModal || hasOpenOverlay()) {
        return;
      }
      if (event.key === "?") {
        event.preventDefault();
        current.onToggleHelp();
        return;
      }
      if (event.shiftKey) {
        return;
      }
      switch (event.key) {
        case "h":
        case "ArrowLeft":
          if (current.onBoard) {
            event.preventDefault();
            current.onNavigate("left");
          }
          break;
        case "j":
        case "ArrowDown":
          if (current.onBoard) {
            event.preventDefault();
            current.onNavigate("down");
          }
          break;
        case "k":
        case "ArrowUp":
          if (current.onBoard) {
            event.preventDefault();
            current.onNavigate("up");
          }
          break;
        case "l":
        case "ArrowRight":
          if (current.onBoard) {
            event.preventDefault();
            current.onNavigate("right");
          }
          break;
        case "Enter":
          if (current.onBoard) {
            const target = event.target instanceof HTMLElement ? event.target : null;
            const cardTile = target?.closest<HTMLElement>(".card-tile") ?? null;
            if (cardTile?.dataset.taskId) {
              event.preventDefault();
              current.onOpenSelected(cardTile.dataset.taskId);
            } else if (!target || target.closest("button, a") === null) {
              event.preventDefault();
              current.onOpenSelected();
            }
          }
          break;
        case "/":
          event.preventDefault();
          current.onFocusSearch();
          break;
        case "m":
          if (current.onBoard) {
            event.preventDefault();
            current.onOpenActions();
          }
          break;
        case "g":
          event.preventDefault();
          current.onOpenIssues();
          break;
        case "c":
          event.preventDefault();
          current.onOpenChat();
          break;
        case "o":
          event.preventDefault();
          current.onOpenOptions();
          break;
        case "a":
          if (current.onBoard) {
            event.preventDefault();
            current.onToggleArchived();
          }
          break;
        case "r":
          event.preventDefault();
          current.onRefresh();
          break;
        case "t":
          event.preventDefault();
          current.onCycleTheme();
          break;
        case "y":
          if (current.onBoard) {
            event.preventDefault();
            current.onCopyTaskId();
          }
          break;
      }
    };

    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);
}
