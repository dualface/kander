import { useLayoutEffect, useRef, type FocusEvent, type RefObject } from "react";

const FOCUSABLE_SELECTOR = 'button:not(:disabled), a[href], input:not(:disabled), [tabindex]:not([tabindex="-1"])';

interface SavedFocus {
  element: HTMLElement;
  section: HTMLElement | null;
  index: number;
  top: number;
}

function isInContainerViewport(el: HTMLElement, container: HTMLElement): boolean {
  const cRect = container.getBoundingClientRect();
  const rect = el.getBoundingClientRect();
  if (cRect.height === 0 || rect.height === 0) {
    return false;
  }
  return rect.bottom > cRect.top && rect.top < cRect.bottom;
}

function pickNearestByTop(candidates: readonly HTMLElement[], targetTop: number): HTMLElement {
  let best = candidates[0];
  let bestDist = Math.abs(best.getBoundingClientRect().top - targetTop);
  for (let i = 1; i < candidates.length; i += 1) {
    const dist = Math.abs(candidates[i].getBoundingClientRect().top - targetTop);
    if (dist < bestDist) {
      best = candidates[i];
      bestDist = dist;
    }
  }
  return best;
}

function pickFallbackControl(container: HTMLElement, saved: SavedFocus): HTMLElement | null {
  const all = Array.from(container.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR));
  if (all.length === 0) {
    return null;
  }
  const hasGeometry = container.getBoundingClientRect().height > 0;
  let inSection: HTMLElement[] = [];
  if (saved.section && saved.section.isConnected && container.contains(saved.section)) {
    inSection = Array.from(saved.section.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR));
    if (hasGeometry && inSection.length > 0) {
      const visibleInSection = inSection.filter((el) => isInContainerViewport(el, container));
      if (visibleInSection.length > 0) {
        return pickNearestByTop(visibleInSection, saved.top);
      }
    }
  }
  if (hasGeometry) {
    const visible = all.filter((el) => isInContainerViewport(el, container));
    if (visible.length > 0) {
      return pickNearestByTop(visible, saved.top);
    }
  }
  if (inSection.length > 0) {
    return inSection[Math.min(saved.index, inSection.length - 1)] ?? inSection[0];
  }
  return all[Math.min(saved.index, all.length - 1)] ?? all[0];
}

export function useOverviewFocusPreserve(containerRef: RefObject<HTMLElement | null>, deps: readonly unknown[]) {
  const savedFocusRef = useRef<SavedFocus | null>(null);

  const onFocusCapture = (event: FocusEvent<HTMLElement>) => {
    const target = event.target;
    if (!(target instanceof HTMLElement)) {
      savedFocusRef.current = null;
      return;
    }
    const container = containerRef.current;
    const section = target.closest<HTMLElement>(".project-card, .inflight-group");
    const scope = section ?? container;
    const list = scope ? Array.from(scope.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR)) : [];
    const index = Math.max(0, list.indexOf(target));
    savedFocusRef.current = {
      element: target,
      section,
      index,
      top: target.getBoundingClientRect().top,
    };
  };

  const onBlurCapture = (event: FocusEvent<HTMLElement>) => {
    const target = event.target;
    const next = event.relatedTarget;
    if (target instanceof HTMLElement && target.isConnected && (!(next instanceof Node) || !event.currentTarget.contains(next))) {
      savedFocusRef.current = null;
    }
  };

  const onScroll = () => {
    const saved = savedFocusRef.current;
    if (saved && saved.element.isConnected) {
      saved.top = saved.element.getBoundingClientRect().top;
    }
  };

  useLayoutEffect(() => {
    const saved = savedFocusRef.current;
    if (saved === null || saved.element.isConnected) {
      return;
    }
    const container = containerRef.current;
    if (!container) {
      savedFocusRef.current = null;
      return;
    }
    const active = document.activeElement;
    if (active instanceof HTMLElement && active !== document.body && container.contains(active)) {
      const section = active.closest<HTMLElement>(".project-card, .inflight-group");
      const scope = section ?? container;
      const list = Array.from(scope.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR));
      savedFocusRef.current = {
        element: active,
        section,
        index: Math.max(0, list.indexOf(active)),
        top: active.getBoundingClientRect().top,
      };
      return;
    }
    const fallback = pickFallbackControl(container, saved);
    if (fallback) {
      fallback.focus({ preventScroll: true });
      const section = fallback.closest<HTMLElement>(".project-card, .inflight-group");
      const scope = section ?? container;
      const list = Array.from(scope.querySelectorAll<HTMLElement>(FOCUSABLE_SELECTOR));
      savedFocusRef.current = {
        element: fallback,
        section,
        index: Math.max(0, list.indexOf(fallback)),
        top: fallback.getBoundingClientRect().top,
      };
      return;
    }
    container.focus({ preventScroll: true });
    savedFocusRef.current = null;
  }, deps);

  return { onFocusCapture, onBlurCapture, onScroll };
}
