import { useCallback, useEffect, useRef } from "react";
import type { EventsFrame } from "../types";

export function useDebouncedRefresh(delay: number, flush: (taskIds: ReadonlySet<string>, projectWide: boolean) => void) {
  const pending = useRef(new Set<string>());
  const projectWide = useRef(false);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const flushRef = useRef(flush);
  useEffect(() => {
    flushRef.current = flush;
  });
  useEffect(() => () => clearTimeout(timer.current), []);
  return useCallback(
    (frame: EventsFrame) => {
      if (frame.events.length === 0) {
        return;
      }
      for (const event of frame.events) {
        if (event.task_id) {
          pending.current.add(event.task_id);
        } else {
          projectWide.current = true;
        }
      }
      clearTimeout(timer.current);
      timer.current = setTimeout(() => {
        const ids = pending.current;
        const wide = projectWide.current;
        pending.current = new Set();
        projectWide.current = false;
        flushRef.current(ids, wide);
      }, delay);
    },
    [delay],
  );
}
