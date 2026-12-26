import { useCallback, useEffect, useRef, useState } from "react";
import { errorMessage, isAbort, type ApiClient } from "../api";
import type { BoardResponse } from "../types";

export interface BoardState {
  data: BoardResponse | null;
  loading: boolean;
  error: string;
}

export function useBoard(api: ApiClient, project: string, includeArchived: boolean, query: string) {
  const [state, setState] = useState<BoardState>({ data: null, loading: true, error: "" });
  const sequence = useRef(0);
  const controller = useRef<AbortController | null>(null);
  const filters = useRef({ includeArchived, query });
  const loadedProject = useRef(project);
  filters.current = { includeArchived, query };

  const reload = useCallback(async (): Promise<BoardResponse | null> => {
    controller.current?.abort();
    const current = new AbortController();
    controller.current = current;
    const id = ++sequence.current;
    const switched = loadedProject.current !== project;
    loadedProject.current = project;
    setState((previous) => (switched ? { data: null, loading: true, error: "" } : { ...previous, loading: true }));
    try {
      const data = await api.board(project, filters.current.includeArchived, filters.current.query, current.signal);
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
    }
  }, [api, project]);

  useEffect(() => {
    void reload();
    return () => {
      sequence.current += 1;
      controller.current?.abort();
    };
  }, [reload, includeArchived, query]);

  return { ...state, reload };
}
