import { useSyncExternalStore } from "react";
import type { AppView } from "../typesM2";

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

export function parseViewHash(hash: string): AppView {
  if (hash === "#/issues" || hash.startsWith("#/issues/")) {
    return "issues";
  }
  if (hash === "#/options" || hash.startsWith("#/options/")) {
    return "options";
  }
  if (hash === "#/doctor" || hash.startsWith("#/doctor/")) {
    return "doctor";
  }
  if (hash === "#/agents" || hash.startsWith("#/agents/")) {
    return "agents";
  }
  if (hash === "#/hooks" || hash.startsWith("#/hooks/")) {
    return "hooks";
  }
  return "board";
}

export function viewHash(view: AppView): string {
  return view === "board" ? "#/" : `#/${view}`;
}

function subscribe(callback: () => void): () => void {
  window.addEventListener("hashchange", callback);
  return () => window.removeEventListener("hashchange", callback);
}

export function useTaskRoute(): string | null {
  const hash = useSyncExternalStore(subscribe, () => window.location.hash);
  return parseTaskHash(hash);
}

export function useAppView(): AppView {
  const hash = useSyncExternalStore(subscribe, () => window.location.hash);
  return parseViewHash(hash);
}

export function navigateView(view: AppView): void {
  window.location.hash = viewHash(view);
}

export function navigateTask(id: string): void {
  window.location.hash = taskHash(id);
}

export function closeTaskRoute(): void {
  window.location.hash = "#/";
}
