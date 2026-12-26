import { useCallback, useEffect, useState } from "react";
import { errorMessage, type ApiClient } from "../api";
import { LANGUAGE_KEY, readStored, writeStored } from "../storage";
import type { Meta } from "../types";

export interface MetaState {
  status: "loading" | "ready" | "error";
  meta: Meta | null;
  error: string;
}

export function useMeta(api: ApiClient): [MetaState, (language: string) => Promise<void>] {
  const [state, setState] = useState<MetaState>({ status: "loading", meta: null, error: "" });
  useEffect(() => {
    let cancelled = false;
    const load = async () => {
      try {
        let meta = await api.meta();
        const stored = readStored(LANGUAGE_KEY);
        if (stored && stored !== meta.language && meta.supported_languages.includes(stored)) {
          const preferred = await api.meta(stored).catch(() => null);
          if (preferred) {
            meta = preferred;
          }
        }
        api.csrf = meta.csrf_token;
        if (!cancelled) {
          setState({ status: "ready", meta, error: "" });
        }
      } catch (error) {
        if (!cancelled) {
          setState({ status: "error", meta: null, error: errorMessage(error) });
        }
      }
    };
    void load();
    return () => {
      cancelled = true;
    };
  }, [api]);
  const changeLanguage = useCallback(
    async (language: string) => {
      const meta = await api.meta(language);
      api.csrf = meta.csrf_token;
      writeStored(LANGUAGE_KEY, language);
      setState((current) => ({ ...current, status: "ready", meta }));
    },
    [api],
  );
  return [state, changeLanguage];
}
