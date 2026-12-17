import { useEffect, useState } from "react";
import { errorMessage, isAbort, type ApiClient } from "../api";
import type { DocumentResponse } from "../types";

interface DocumentState {
  key: string;
  doc: DocumentResponse | null;
  error: string;
}

export function useDocument(api: ApiClient, project: string, taskId: string, path: string, enabled: boolean, tick: number) {
  const key = `${taskId}\u0000${path}`;
  const [state, setState] = useState<DocumentState>({ key: "", doc: null, error: "" });
  useEffect(() => {
    if (!enabled) {
      return undefined;
    }
    const controller = new AbortController();
    api
      .document(project, taskId, path, controller.signal)
      .then((doc) => {
        if (!controller.signal.aborted) {
          setState({ key, doc, error: "" });
        }
      })
      .catch((error: unknown) => {
        if (!controller.signal.aborted && !isAbort(error)) {
          setState((previous) => ({ key, doc: previous.key === key ? previous.doc : null, error: errorMessage(error) }));
        }
      });
    return () => controller.abort();
  }, [api, project, taskId, path, enabled, tick, key]);
  if (state.key !== key) {
    return { doc: null, error: "", loading: enabled };
  }
  return { doc: state.doc, error: state.error, loading: false };
}
