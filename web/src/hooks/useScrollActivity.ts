import { useEffect } from "react";

export const SCROLL_HIDE_DELAY_MS = 800;

export function useScrollActivity(): void {
  useEffect(() => {
    const timers = new Map<Element, ReturnType<typeof setTimeout>>();

    const onScroll = (event: Event) => {
      const target = event.target;
      if (!(target instanceof Element)) {
        return;
      }
      const existing = timers.get(target);
      if (existing !== undefined) {
        window.clearTimeout(existing);
      }
      target.setAttribute("data-scrolling", "");
      const timerId = window.setTimeout(() => {
        timers.delete(target);
        target.removeAttribute("data-scrolling");
      }, SCROLL_HIDE_DELAY_MS);
      timers.set(target, timerId);
    };

    document.addEventListener("scroll", onScroll, { capture: true, passive: true });
    return () => {
      document.removeEventListener("scroll", onScroll, { capture: true });
      for (const [element, timerId] of timers) {
        window.clearTimeout(timerId);
        element.removeAttribute("data-scrolling");
      }
      timers.clear();
    };
  }, []);
}
