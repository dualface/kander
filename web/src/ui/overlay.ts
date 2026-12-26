import type { KeyboardEvent as ReactKeyboardEvent } from "react";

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

export function isComposingKey(event: KeyboardEvent | ReactKeyboardEvent): boolean {
  if ("nativeEvent" in event) {
    return event.nativeEvent.isComposing || event.keyCode === 229;
  }
  return event.isComposing || event.keyCode === 229;
}

export function focusables(root: HTMLElement): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)).filter(
    (element) =>
      element.getAttribute("tabindex") !== "-1" &&
      element.closest('[hidden], [inert], [aria-hidden="true"]') === null,
  );
}

export function trapTabKey(
  event: KeyboardEvent | ReactKeyboardEvent<HTMLElement>,
  root: HTMLElement | null,
  extraRoots?: readonly (HTMLElement | null)[],
): void {
  if (event.key !== "Tab" || !root) {
    return;
  }
  const extraItems = extraRoots
    ? extraRoots.flatMap((extra) => (extra && !root.contains(extra) ? focusables(extra) : []))
    : [];
  const items = [...focusables(root), ...extraItems];
  if (items.length === 0) {
    event.preventDefault();
    if (document.activeElement !== root) {
      root.focus();
    }
    return;
  }
  const first = items[0];
  const last = items[items.length - 1];
  const active = document.activeElement as HTMLElement | null;
  if (extraItems.length > 0) {
    const idx = active ? items.indexOf(active) : -1;
    event.preventDefault();
    if (idx === -1) {
      (event.shiftKey ? last : first).focus();
    } else {
      const nextIdx = (idx + (event.shiftKey ? -1 : 1) + items.length) % items.length;
      items[nextIdx].focus();
    }
    return;
  }
  if (event.shiftKey && (active === first || active === root || !root.contains(active))) {
    event.preventDefault();
    last.focus();
  } else if (!event.shiftKey && (active === last || !root.contains(active))) {
    event.preventDefault();
    first.focus();
  }
}

function readSpaceToken(name: string, fallback: number): number {
  if (typeof window === "undefined" || typeof document === "undefined") {
    return fallback;
  }
  const raw = window.getComputedStyle(document.documentElement).getPropertyValue(name).trim();
  const parsed = Number.parseFloat(raw);
  return Number.isFinite(parsed) && parsed > 0 ? parsed : fallback;
}

export interface FloatingPosition {
  top: number;
  left: number;
  maxWidth: number;
  maxHeight: number;
  placement: "bottom" | "top";
}

export function isEditableElement(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) {
    return false;
  }
  return Boolean(target.closest('input, textarea, select, [contenteditable=""], [contenteditable="true"]'));
}

export function computeFloatingPosition(
  anchor: DOMRect,
  popupWidth: number,
  popupHeight: number,
  viewportWidth: number,
  viewportHeight: number,
  align: "start" | "end" = "start",
): FloatingPosition {
  const margin = readSpaceToken("--space-8", 8);
  const gap = readSpaceToken("--space-6", 6);
  const maxWidth = Math.max(120, viewportWidth - margin * 2);
  const maxViewportHeight = Math.max(80, viewportHeight - margin * 2);
  const clampedWidth = Math.min(popupWidth, maxWidth);
  const spaceBelow = Math.max(0, Math.min(maxViewportHeight, viewportHeight - anchor.bottom - gap - margin));
  const spaceAbove = Math.max(0, Math.min(maxViewportHeight, anchor.top - gap - margin));

  const placement: "bottom" | "top" = popupHeight <= spaceBelow || spaceBelow >= spaceAbove ? "bottom" : "top";
  const maxHeight = Math.min(maxViewportHeight, Math.max(80, placement === "bottom" ? spaceBelow : spaceAbove));
  const effectiveHeight = Math.min(popupHeight, maxHeight);

  let top = placement === "bottom" ? anchor.bottom + gap : anchor.top - gap - effectiveHeight;
  top = Math.max(margin, Math.min(top, viewportHeight - margin - effectiveHeight));

  let left = align === "end" ? anchor.right - clampedWidth : anchor.left;
  left = Math.max(margin, Math.min(left, viewportWidth - margin - clampedWidth));

  return { top, left, maxWidth, maxHeight, placement };
}
