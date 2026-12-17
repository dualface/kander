import { useSyncExternalStore } from "react";

const PREFIX = "#/task/";

export function parseTaskHash(hash: string): string | null {
  if (!hash.startsWith(PREFIX)) {
    return null;
  }
  const raw = hash.slice(PREFIX.length);
  if (raw === "") {
    return null;
  }
  try {
    return decodeURIComponent(raw);
  } catch {
    return null;
  }
}

export function taskHash(id: string): string {
  return `${PREFIX}${encodeURIComponent(id)}`;
}

function subscribe(callback: () => void): () => void {
  window.addEventListener("hashchange", callback);
  return () => window.removeEventListener("hashchange", callback);
}

export function useTaskRoute(): string | null {
  const hash = useSyncExternalStore(subscribe, () => window.location.hash);
  return parseTaskHash(hash);
}

export function closeTaskRoute(): void {
  window.location.hash = "#/";
}
