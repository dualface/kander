import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { errorMessage, isAbort, type ApiClient } from "../api";
import type { EventRecord, HistoryResponse } from "../types";

interface TimelineState {
  taskId: string;
  events: EventRecord[];
  hasMore: boolean;
  before: number | undefined;
  loading: boolean;
  loadingMore: boolean;
  error: string;
}

const EMPTY: TimelineState = { taskId: "", events: [], hasMore: false, before: undefined, loading: false, loadingMore: false, error: "" };

export function mergeEvents(current: EventRecord[], incoming: EventRecord[]): EventRecord[] {
  const bySeq = new Map<number, EventRecord>();
  for (const event of [...current, ...incoming]) {
    bySeq.set(event.seq, event);
  }
  return [...bySeq.values()].sort((left, right) => right.seq - left.seq);
}

export function useTimeline(api: ApiClient, project: string, taskId: string, enabled: boolean, tick: number) {
  const [state, setState] = useState<TimelineState>(EMPTY);
  const moreController = useRef<AbortController | null>(null);
  const latest = useRef(state);
  useLayoutEffect(() => {
    latest.current = state;
  });

  useEffect(() => {
    if (!enabled) {
      return undefined;
    }
    const controller = new AbortController();
    setState((previous) => (previous.taskId === taskId ? { ...previous, loading: true, error: "" } : { ...EMPTY, taskId, loading: true }));
    api
      .history(project, taskId, undefined, controller.signal)
      .then((page: HistoryResponse) => {
        if (controller.signal.aborted) {
          return;
        }
        setState((previous) => {
          const base = previous.taskId === taskId ? previous : { ...EMPTY, taskId };
          const keepOlder = base.events.length > page.events.length;
          return {
            ...base,
            events: mergeEvents(base.events, page.events),
            hasMore: keepOlder ? base.hasMore : page.has_more,
            before: keepOlder ? base.before : page.next_before_seq,
            loading: false,
            error: "",
          };
        });
      })
      .catch((error: unknown) => {
        if (!controller.signal.aborted && !isAbort(error)) {
          setState((previous) => ({ ...previous, loading: false, error: errorMessage(error) }));
        }
      });
    return () => controller.abort();
  }, [api, project, taskId, enabled, tick]);

  useEffect(() => () => moreController.current?.abort(), [taskId]);

  const loadMore = useCallback(() => {
    const current = latest.current;
    if (current.loadingMore || !current.hasMore) {
      return;
    }
    moreController.current?.abort();
    const controller = new AbortController();
    moreController.current = controller;
    setState((previous) => ({ ...previous, loadingMore: true, error: "" }));
    api
      .history(project, taskId, current.before, controller.signal)
      .then((page) => {
        if (controller.signal.aborted) {
          return;
        }
        setState((previous) => ({
          ...previous,
          events: mergeEvents(previous.events, page.events),
          hasMore: page.has_more,
          before: page.next_before_seq,
          loadingMore: false,
        }));
      })
      .catch((error: unknown) => {
        if (!controller.signal.aborted && !isAbort(error)) {
          setState((previous) => ({ ...previous, loadingMore: false, error: errorMessage(error) }));
        }
      });
  }, [api, project, taskId]);

  const visible = state.taskId === taskId ? state : { ...EMPTY, taskId, loading: enabled };
  return { ...visible, loadMore };
}
