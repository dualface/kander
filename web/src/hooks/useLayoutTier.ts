import { useSyncExternalStore } from "react";

export type LayoutTier = "wide" | "medium" | "narrow";

const WIDE_QUERY = "(min-width: 1044px)";
const MEDIUM_QUERY = "(min-width: 780px)";
const DETAIL_COLLAPSE_QUERY = "(max-width: 1423px)";

function matchesQuery(query: string): boolean {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return false;
  }
  return window.matchMedia(query).matches;
}

function subscribeMedia(queries: readonly string[], callback: () => void): () => void {
  if (typeof window === "undefined" || typeof window.matchMedia !== "function") {
    return () => undefined;
  }
  const lists = queries.map((query) => window.matchMedia(query));
  for (const list of lists) {
    if (typeof list.addEventListener === "function") {
      list.addEventListener("change", callback);
    } else if (typeof list.addListener === "function") {
      list.addListener(callback);
    }
  }
  return () => {
    for (const list of lists) {
      if (typeof list.removeEventListener === "function") {
        list.removeEventListener("change", callback);
      } else if (typeof list.removeListener === "function") {
        list.removeListener(callback);
      }
    }
  };
}

function readLayoutTier(): LayoutTier {
  if (matchesQuery(WIDE_QUERY)) {
    return "wide";
  }
  if (matchesQuery(MEDIUM_QUERY)) {
    return "medium";
  }
  return "narrow";
}

function subscribeTier(callback: () => void): () => void {
  return subscribeMedia([WIDE_QUERY, MEDIUM_QUERY], callback);
}

function subscribeDetailCollapse(callback: () => void): () => void {
  return subscribeMedia([DETAIL_COLLAPSE_QUERY], callback);
}

export function useLayoutTier(): LayoutTier {
  return useSyncExternalStore(subscribeTier, readLayoutTier, () => "wide");
}

export function useDetailCollapsesSidebar(): boolean {
  return useSyncExternalStore(
    subscribeDetailCollapse,
    () => matchesQuery(DETAIL_COLLAPSE_QUERY),
    () => false,
  );
}
