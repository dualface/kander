import { useEffect, useState } from "react";
import { errorMessage, isAbort, type ApiClient } from "../api";
import type { TaskDetail } from "../types";

interface DetailState {
  key: string;
  detail: TaskDetail | null;
  error: string;
  loading: boolean;
}

export function useTaskDetail(api: ApiClient, project: string, taskId: string | null, language: string, tick: number) {
  const key = taskId === null ? "" : `${project}\u0000${taskId}`;
  const [state, setState] = useState<DetailState>({ key: "", detail: null, error: "", loading: false });
  useEffect(() => {
    if (taskId === null) {
      return undefined;
    }
    const controller = new AbortController();
    setState((previous) => (previous.key === key ? { ...previous, loading: true } : { key, detail: null, error: "", loading: true }));
    api
      .task(project, taskId, language, controller.signal)
      .then((detail) => {
        if (!controller.signal.aborted) {
          setState({ key, detail, error: "", loading: false });
        }
      })
      .catch((error: unknown) => {
        if (!controller.signal.aborted && !isAbort(error)) {
          setState((previous) => ({ key, detail: previous.key === key ? previous.detail : null, error: errorMessage(error), loading: false }));
        }
      });
    return () => controller.abort();
  }, [api, project, taskId, language, tick, key]);
  if (taskId === null || state.key !== key) {
    return { detail: null, error: "", loading: taskId !== null };
  }
  return { detail: state.detail, error: state.error, loading: state.loading };
}
