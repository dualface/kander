import type { KeyboardEvent } from "react";

const FOCUSABLE_SELECTOR =
  'a[href], button:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';

const overlayStack: symbol[] = [];

export function pushOverlay(id: symbol): void {
  const index = overlayStack.indexOf(id);
  if (index !== -1) {
    overlayStack.splice(index, 1);
  }
  overlayStack.push(id);
}

export function popOverlay(id: symbol): void {
  const index = overlayStack.indexOf(id);
  if (index !== -1) {
    overlayStack.splice(index, 1);
  }
}

export function isTopOverlay(id: symbol): boolean {
  return overlayStack.length > 0 && overlayStack[overlayStack.length - 1] === id;
}

export function hasOpenOverlay(): boolean {
  return overlayStack.length > 0;
}

export function focusables(root: HTMLElement): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)).filter(
    (element) => !element.hasAttribute("hidden") && element.getAttribute("aria-hidden") !== "true",
  );
}

export function trapTabKey(event: KeyboardEvent<HTMLElement>, root: HTMLElement | null): void {
  if (event.key !== "Tab" || !root) {
    return;
  }
  const items = focusables(root);
  if (items.length === 0) {
    event.preventDefault();
    return;
  }
  const first = items[0];
  const last = items[items.length - 1];
  const active = document.activeElement;
  if (event.shiftKey && (active === first || active === root || !root.contains(active))) {
    event.preventDefault();
    last.focus();
  } else if (!event.shiftKey && (active === last || !root.contains(active))) {
    event.preventDefault();
    first.focus();
  }
}

export interface FloatingPosition {
  top: number;
  left: number;
  maxWidth: number;
  maxHeight: number;
  placement: "bottom" | "top";
}

export function computeFloatingPosition(
  anchor: DOMRect,
  popupWidth: number,
  popupHeight: number,
  viewportWidth: number,
  viewportHeight: number,
  align: "start" | "end" = "start",
): FloatingPosition {
  const margin = 8;
  const gap = 6;
  const maxWidth = Math.max(120, viewportWidth - margin * 2);
  const clampedWidth = Math.min(popupWidth, maxWidth);
  const spaceBelow = Math.max(0, viewportHeight - anchor.bottom - gap - margin);
  const spaceAbove = Math.max(0, anchor.top - gap - margin);

  const placement: "bottom" | "top" = popupHeight <= spaceBelow || spaceBelow >= spaceAbove ? "bottom" : "top";
  const maxHeight = Math.max(80, placement === "bottom" ? spaceBelow : spaceAbove);
  const effectiveHeight = Math.min(popupHeight, maxHeight);

  let top = placement === "bottom" ? anchor.bottom + gap : anchor.top - gap - effectiveHeight;
  top = Math.max(margin, Math.min(top, viewportHeight - margin - effectiveHeight));

  let left = align === "end" ? anchor.right - clampedWidth : anchor.left;
  left = Math.max(margin, Math.min(left, viewportWidth - margin - clampedWidth));

  return { top, left, maxWidth, maxHeight, placement };
}
