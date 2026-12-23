import { useLayoutEffect, useRef, type FocusEvent, type RefObject } from "react";

const FOCUSABLE_SELECTOR = 'button:not(:disabled), a[href], input:not(:disabled), [tabindex]:not([tabindex="-1"])';

export function useOverviewFocusPreserve(containerRef: RefObject<HTMLElement | null>, deps: readonly unknown[]) {
  const focusedInsideRef = useRef<HTMLElement | null>(null);

  const onFocusCapture = (event: FocusEvent<HTMLElement>) => {
    focusedInsideRef.current = event.target instanceof HTMLElement ? event.target : null;
  };

  const onBlurCapture = (event: FocusEvent<HTMLElement>) => {
    const target = event.target;
    const next = event.relatedTarget;
    if (target instanceof HTMLElement && target.isConnected && (!(next instanceof Node) || !event.currentTarget.contains(next))) {
      focusedInsideRef.current = null;
    }
  };

  useLayoutEffect(() => {
    const last = focusedInsideRef.current;
    if (last === null || last.isConnected) {
      return;
    }
    const container = containerRef.current;
    if (!container) {
      focusedInsideRef.current = null;
      return;
    }
    const active = document.activeElement;
    if (active instanceof HTMLElement && active !== document.body && container.contains(active)) {
      focusedInsideRef.current = active;
      return;
    }
    const fallback = container.querySelector<HTMLElement>(FOCUSABLE_SELECTOR);
    if (fallback) {
      fallback.focus();
      focusedInsideRef.current = fallback;
      return;
    }
    container.focus();
    focusedInsideRef.current = container;
  }, deps);

  return { onFocusCapture, onBlurCapture };
}
