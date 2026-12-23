import { useCallback, useEffect, useRef, useState } from "react";
import { errorMessage, isAbort, type ApiClient } from "../api";
import type { ConnectionState, OverviewResponse } from "../types";
import { useDebouncedRefresh } from "./useDebouncedRefresh";
import { useEventStream } from "./useEventStream";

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
  const controller = useRef<AbortController | null>(null);
  const activeRef = useRef(active);
  const inFlightRef = useRef(false);
  const pendingEventRefreshRef = useRef(false);
  activeRef.current = active;

  const reload = useCallback(async (): Promise<OverviewResponse | null> => {
    controller.current?.abort();
    const current = new AbortController();
    controller.current = current;
    const id = ++sequence.current;
    inFlightRef.current = true;
    setState((previous) => ({ ...previous, loading: true }));
    try {
      const data = await api.overview(current.signal);
      if (id !== sequence.current) {
        return null;
      }
      setState({ data, loading: false, error: "" });
      return data;
    } catch (error) {
      if (id !== sequence.current || isAbort(error)) {
        return null;
      }
      setState((previous) => ({ ...previous, loading: false, error: errorMessage(error) }));
      return null;
    } finally {
      if (id === sequence.current) {
        inFlightRef.current = false;
        if (pendingEventRefreshRef.current && activeRef.current) {
          pendingEventRefreshRef.current = false;
          void reload();
        }
      }
    }
  }, [api]);

  useEffect(() => {
    if (!active) {
      sequence.current += 1;
      inFlightRef.current = false;
      pendingEventRefreshRef.current = false;
      controller.current?.abort();
      controller.current = null;
      return;
    }
    void reload();
    return () => {
      sequence.current += 1;
      inFlightRef.current = false;
      pendingEventRefreshRef.current = false;
      controller.current?.abort();
      controller.current = null;
    };
  }, [active, refreshTick, reload]);

  const scheduleRefresh = useDebouncedRefresh(
    300,
    () => {
      if (!activeRef.current) {
        return;
      }
      if (inFlightRef.current) {
        pendingEventRefreshRef.current = true;
        return;
      }
      void reload();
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
