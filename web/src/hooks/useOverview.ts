import { useCallback, useEffect, useRef, useState } from "react";
import { errorMessage, isAbort, type ApiClient } from "../api";
import type { ConnectionState, OverviewResponse } from "../types";
import { useDebouncedRefresh } from "./useDebouncedRefresh";
import { useEventStream } from "./useEventStream";

const MAX_CONCURRENT_OVERVIEW_READS = 2;

export interface OverviewState {
  data: OverviewResponse | null;
  loading: boolean;
  error: string;
  connection: ConnectionState;
  reload: () => Promise<OverviewResponse | null>;
}

export function useOverview(api: ApiClient, active: boolean, eventsEnabled: boolean, refreshTick: number): OverviewState {
  const [state, setState] = useState<{ data: OverviewResponse | null; loading: boolean; error: string }>({
    data: null,
    loading: false,
    error: "",
  });
  const sequence = useRef(0);
  const appliedSequence = useRef(0);
  const inFlight = useRef(new Set<AbortController>());
  const activeRef = useRef(active);
  const pendingEventRefresh = useRef(false);
  activeRef.current = active;

  const abortAll = useCallback(() => {
    for (const ctrl of inFlight.current) {
      ctrl.abort();
    }
    inFlight.current.clear();
  }, []);

  const runFetch = useCallback(
    async (abortExisting: boolean): Promise<OverviewResponse | null> => {
      if (abortExisting) {
        abortAll();
      }
      const current = new AbortController();
      inFlight.current.add(current);
      const id = ++sequence.current;
      setState((previous) => ({ ...previous, loading: true }));
      try {
        const data = await api.overview(current.signal);
        if (!activeRef.current || id < appliedSequence.current) {
          return null;
        }
        appliedSequence.current = id;
        setState({ data, loading: inFlight.current.size > 1, error: "" });
        return data;
      } catch (error) {
        if (!activeRef.current || isAbort(error) || id < appliedSequence.current) {
          return null;
        }
        appliedSequence.current = id;
        setState((previous) => ({ ...previous, loading: inFlight.current.size > 1, error: errorMessage(error) }));
        return null;
      } finally {
        inFlight.current.delete(current);
        if (activeRef.current) {
          if (pendingEventRefresh.current && inFlight.current.size < MAX_CONCURRENT_OVERVIEW_READS) {
            pendingEventRefresh.current = false;
            void runFetch(false);
          } else if (inFlight.current.size === 0) {
            setState((previous) => (previous.loading ? { ...previous, loading: false } : previous));
          }
        }
      }
    },
    [api, abortAll],
  );

  const reload = useCallback(() => runFetch(true), [runFetch]);

  useEffect(() => {
    if (!active) {
      sequence.current += 1;
      appliedSequence.current = sequence.current;
      pendingEventRefresh.current = false;
      abortAll();
      return;
    }
    void reload();
    return () => {
      sequence.current += 1;
      appliedSequence.current = sequence.current;
      pendingEventRefresh.current = false;
      abortAll();
    };
  }, [active, refreshTick, reload, abortAll]);

  const scheduleRefresh = useDebouncedRefresh(
    300,
    () => {
      if (!activeRef.current) {
        return;
      }
      if (inFlight.current.size >= MAX_CONCURRENT_OVERVIEW_READS) {
        pendingEventRefresh.current = true;
        return;
      }
      void runFetch(false);
    },
    1000,
  );

  const connection = useEventStream({
    enabled: active && eventsEnabled && state.data !== null,
    streamKey: "overview",
    startCursor: state.data?.cursor ?? "",
    url: (cursor) => api.overviewEventsUrl(cursor),
    onEvents: scheduleRefresh,
    onReset: async (resetCursor) => {
      const next = await reload();
      return next?.cursor || resetCursor || "";
    },
  });

  return {
    data: state.data,
    loading: state.loading,
    error: state.error,
    connection,
    reload,
  };
}
