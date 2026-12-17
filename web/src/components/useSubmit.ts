import { useCallback, useEffect, useRef, useState } from "react";
import { ApiError, errorMessage } from "../api";

export function useSubmit(onConflict: () => void) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const active = useRef(false);
  const mounted = useRef(true);
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  const run = useCallback(
    async (job: () => Promise<void>) => {
      if (active.current) {
        return;
      }
      active.current = true;
      setBusy(true);
      setError("");
      try {
        await job();
      } catch (failure) {
        if (mounted.current) {
          setError(errorMessage(failure));
        }
        if (failure instanceof ApiError && failure.code === "revision_conflict") {
          onConflict();
        }
      } finally {
        active.current = false;
        if (mounted.current) {
          setBusy(false);
        }
      }
    },
    [onConflict],
  );
  return { busy, error, setError, run };
}
