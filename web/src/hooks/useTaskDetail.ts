import { useEffect, useState } from "react";
import { errorMessage, isAbort, type ApiClient } from "../api";
import type { TaskDetail } from "../types";

interface DetailState {
  taskId: string;
  detail: TaskDetail | null;
  error: string;
  loading: boolean;
}

export function useTaskDetail(api: ApiClient, project: string, taskId: string | null, language: string, tick: number) {
  const [state, setState] = useState<DetailState>({ taskId: "", detail: null, error: "", loading: false });
  useEffect(() => {
    if (taskId === null) {
      return undefined;
    }
    const controller = new AbortController();
    setState((previous) => (previous.taskId === taskId ? { ...previous, loading: true } : { taskId, detail: null, error: "", loading: true }));
    api
      .task(project, taskId, language, controller.signal)
      .then((detail) => {
        if (!controller.signal.aborted) {
          setState({ taskId, detail, error: "", loading: false });
        }
      })
      .catch((error: unknown) => {
        if (!controller.signal.aborted && !isAbort(error)) {
          setState((previous) => ({ taskId, detail: previous.taskId === taskId ? previous.detail : null, error: errorMessage(error), loading: false }));
        }
      });
    return () => controller.abort();
  }, [api, project, taskId, language, tick]);
  if (taskId === null || state.taskId !== taskId) {
    return { detail: null, error: "", loading: taskId !== null };
  }
  return { detail: state.detail, error: state.error, loading: state.loading };
}
