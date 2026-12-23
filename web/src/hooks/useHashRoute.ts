import { useEffect, useSyncExternalStore } from "react";
import type { AppView, SettingsSection } from "../typesSettings";

const PROJECTS_PREFIX = "#/projects";
const INFLIGHT_PREFIX = "#/inflight";
const TASK_PREFIX = "#/task/";
const ISSUES_PREFIX = "#/issues";
const SETTINGS_PREFIX = "#/settings";

export const SETTINGS_SECTIONS: readonly SettingsSection[] = [
  "general",
  "execution",
  "review",
  "workflow",
  "agents",
  "hooks",
  "doctor",
];

const SETTINGS_SECTION_SET = new Set<string>(SETTINGS_SECTIONS);

type HashChangeGuard = (event: HashChangeEvent) => boolean;

let activeHashGuard: HashChangeGuard | null = null;
let lastHistoryPos = 0;
let lastAllowedHash = "";
let frozenHash: string | null = null;
const routeListeners = new Set<() => void>();

function notifyRouteListeners(): void {
  for (const listener of routeListeners) {
    listener();
  }
}

export function currentHistoryProjectId(): string | null {
  const state = window.history.state as { kanderProjectId?: unknown } | null;
  if (state && typeof state.kanderProjectId === "string" && state.kanderProjectId !== "") {
    return state.kanderProjectId;
  }
  return null;
}

export function stampHistoryProjectId(projectId: string): void {
  if (!projectId || currentHistoryProjectId() === projectId) {
    return;
  }
  const raw = window.history.state;
  const nextState =
    raw !== null && typeof raw === "object" && !Array.isArray(raw)
      ? { ...(raw as Record<string, unknown>), kanderProjectId: projectId }
      : { kanderProjectId: projectId };
  window.history.replaceState(nextState, "", window.location.href);
  notifyRouteListeners();
}

export function setHashChangeGuard(guard: HashChangeGuard | null): void {
  activeHashGuard = guard;
  if (guard === null) {
    frozenHash = null;
    lastHistoryPos = 0;
  }
}

export function currentHistoryIndex(): number | null {
  const state = window.history.state as { kanderHistoryIdx?: unknown } | null;
  if (state && typeof state.kanderHistoryIdx === "number") {
    return state.kanderHistoryIdx;
  }
  return null;
}

export function syncHistoryIndex(pos: number): void {
  lastHistoryPos = pos;
}

export function ensureHistoryIndex(previousPos = lastHistoryPos): number {
  const existing = currentHistoryIndex();
  if (existing !== null) {
    lastHistoryPos = existing;
    return existing;
  }
  const nextPos = previousPos + 1;
  lastHistoryPos = nextPos;
  const raw = window.history.state;
  const nextState =
    raw !== null && typeof raw === "object" && !Array.isArray(raw)
      ? { ...(raw as Record<string, unknown>), kanderHistoryIdx: nextPos }
      : { kanderHistoryIdx: nextPos };
  window.history.replaceState(nextState, "", window.location.href);
  return nextPos;
}

export interface AppRoute {
  view: AppView;
  taskId: string | null;
  taskProjectId: string | null;
  issueNumber: number | null;
  settingsSection: SettingsSection;
  hasExplicitSettingsSection: boolean;
  canonicalHash: string | null;
}

export function isSettingsSection(value: string): value is SettingsSection {
  return SETTINGS_SECTION_SET.has(value);
}

export function parseIssueNumber(raw: string): number | null {
  if (!/^[1-9]\d*$/.test(raw)) {
    return null;
  }
  const parsed = Number(raw);
  return Number.isSafeInteger(parsed) && parsed > 0 ? parsed : null;
}

export function issueHash(number: number): string {
  return `${ISSUES_PREFIX}/${number}`;
}

export function parseTaskHash(hash: string): string | null {
  if (!hash.startsWith(TASK_PREFIX)) {
    return null;
  }
  const raw = hash.slice(TASK_PREFIX.length);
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
  return `${TASK_PREFIX}${encodeURIComponent(id)}`;
}

export function settingsHash(section?: SettingsSection): string {
  return section ? `${SETTINGS_PREFIX}/${section}` : SETTINGS_PREFIX;
}

export function parseRoute(hash: string, taskProjectId: string | null = null): AppRoute {
  if (hash === PROJECTS_PREFIX || hash === `${PROJECTS_PREFIX}/`) {
    return {
      view: "projects",
      taskId: null,
      taskProjectId: null,
      issueNumber: null,
      settingsSection: "general",
      hasExplicitSettingsSection: false,
      canonicalHash: hash === `${PROJECTS_PREFIX}/` ? PROJECTS_PREFIX : null,
    };
  }
  if (hash === INFLIGHT_PREFIX || hash === `${INFLIGHT_PREFIX}/`) {
    return {
      view: "inflight",
      taskId: null,
      taskProjectId: null,
      issueNumber: null,
      settingsSection: "general",
      hasExplicitSettingsSection: false,
      canonicalHash: hash === `${INFLIGHT_PREFIX}/` ? INFLIGHT_PREFIX : null,
    };
  }
  if (hash === ISSUES_PREFIX) {
    return {
      view: "issues",
      taskId: null,
      taskProjectId: null,
      issueNumber: null,
      settingsSection: "general",
      hasExplicitSettingsSection: false,
      canonicalHash: null,
    };
  }
  if (hash.startsWith(`${ISSUES_PREFIX}/`)) {
    const rest = hash.slice(ISSUES_PREFIX.length + 1);
    const parsed = parseIssueNumber(rest);
    if (parsed !== null) {
      return {
        view: "issues",
        taskId: null,
        taskProjectId: null,
        issueNumber: parsed,
        settingsSection: "general",
        hasExplicitSettingsSection: false,
        canonicalHash: null,
      };
    }
    return {
      view: "issues",
      taskId: null,
      taskProjectId: null,
      issueNumber: null,
      settingsSection: "general",
      hasExplicitSettingsSection: false,
      canonicalHash: ISSUES_PREFIX,
    };
  }
  if (hash === "#/options" || hash.startsWith("#/options/")) {
    return {
      view: "settings",
      taskId: null,
      taskProjectId: null,
      issueNumber: null,
      settingsSection: "general",
      hasExplicitSettingsSection: true,
      canonicalHash: settingsHash("general"),
    };
  }
  if (hash === "#/agents" || hash.startsWith("#/agents/")) {
    return {
      view: "settings",
      taskId: null,
      taskProjectId: null,
      issueNumber: null,
      settingsSection: "agents",
      hasExplicitSettingsSection: true,
      canonicalHash: settingsHash("agents"),
    };
  }
  if (hash === "#/hooks" || hash.startsWith("#/hooks/")) {
    return {
      view: "settings",
      taskId: null,
      taskProjectId: null,
      issueNumber: null,
      settingsSection: "hooks",
      hasExplicitSettingsSection: true,
      canonicalHash: settingsHash("hooks"),
    };
  }
  if (hash === "#/doctor" || hash.startsWith("#/doctor/")) {
    return {
      view: "settings",
      taskId: null,
      taskProjectId: null,
      issueNumber: null,
      settingsSection: "doctor",
      hasExplicitSettingsSection: true,
      canonicalHash: settingsHash("doctor"),
    };
  }
  if (hash === SETTINGS_PREFIX || hash === `${SETTINGS_PREFIX}/`) {
    return {
      view: "settings",
      taskId: null,
      taskProjectId: null,
      issueNumber: null,
      settingsSection: "general",
      hasExplicitSettingsSection: false,
      canonicalHash: null,
    };
  }
  if (hash.startsWith(`${SETTINGS_PREFIX}/`)) {
    const rest = hash.slice(SETTINGS_PREFIX.length + 1);
    const segment = rest.split("/")[0] ?? "";
    const resolved: SettingsSection = isSettingsSection(segment) ? segment : "general";
    return {
      view: "settings",
      taskId: null,
      taskProjectId: null,
      issueNumber: null,
      settingsSection: resolved,
      hasExplicitSettingsSection: true,
      canonicalHash: null,
    };
  }
  const parsedTaskId = parseTaskHash(hash);
  return {
    view: "board",
    taskId: parsedTaskId,
    taskProjectId: parsedTaskId !== null ? taskProjectId : null,
    issueNumber: null,
    settingsSection: "general",
    hasExplicitSettingsSection: false,
    canonicalHash: null,
  };
}

export function parseViewHash(hash: string): AppView {
  return parseRoute(hash).view;
}

export function viewHash(view: AppView, settingsSection: SettingsSection = "general"): string {
  if (view === "projects") {
    return PROJECTS_PREFIX;
  }
  if (view === "inflight") {
    return INFLIGHT_PREFIX;
  }
  if (view === "board") {
    return "#/";
  }
  if (view === "issues") {
    return "#/issues";
  }
  return settingsHash(settingsSection);
}

function subscribe(callback: () => void): () => void {
  lastAllowedHash = window.location.hash;
  frozenHash = null;
  routeListeners.add(callback);
  const hashHandler = (event: HashChangeEvent) => {
    if (activeHashGuard && activeHashGuard(event)) {
      frozenHash = window.location.hash === lastAllowedHash ? null : lastAllowedHash;
      return;
    }
    frozenHash = null;
    lastAllowedHash = window.location.hash;
    callback();
  };
  const popHandler = () => {
    if (activeHashGuard && window.location.hash !== lastAllowedHash) {
      return;
    }
    frozenHash = null;
    lastAllowedHash = window.location.hash;
    callback();
  };
  window.addEventListener("hashchange", hashHandler);
  window.addEventListener("popstate", popHandler);
  return () => {
    routeListeners.delete(callback);
    window.removeEventListener("hashchange", hashHandler);
    window.removeEventListener("popstate", popHandler);
  };
}

function routeSnapshot(): string {
  const hash = frozenHash !== null ? frozenHash : window.location.hash;
  const projectId = frozenHash !== null ? "" : (currentHistoryProjectId() ?? "");
  return `${hash}\0${projectId}`;
}

export function useAppRoute(): AppRoute {
  const snapshot = useSyncExternalStore(subscribe, routeSnapshot);
  const sep = snapshot.indexOf("\0");
  const hash = sep >= 0 ? snapshot.slice(0, sep) : snapshot;
  const projectId = sep >= 0 && snapshot.slice(sep + 1) !== "" ? snapshot.slice(sep + 1) : null;
  const route = parseRoute(hash, projectId);
  const canonicalHash = route.canonicalHash;

  useEffect(() => {
    if (canonicalHash !== null && window.location.hash !== canonicalHash) {
      window.history.replaceState(window.history.state, "", canonicalHash);
      lastAllowedHash = canonicalHash;
    }
  }, [canonicalHash]);

  return route;
}

export function useTaskRoute(): string | null {
  return useAppRoute().taskId;
}

export function useAppView(): AppView {
  return useAppRoute().view;
}

export function navigateView(view: AppView, settingsSection: SettingsSection = "general"): void {
  window.location.hash = viewHash(view, settingsSection);
}

export function navigateSettings(section?: SettingsSection): void {
  window.location.hash = settingsHash(section);
}

export function navigateTask(id: string, projectId?: string): void {
  const target = taskHash(id);
  if (projectId) {
    if (window.location.hash !== target) {
      window.history.pushState({ kanderProjectId: projectId }, "", target);
    } else {
      const raw = window.history.state;
      const nextState =
        raw !== null && typeof raw === "object" && !Array.isArray(raw)
          ? { ...(raw as Record<string, unknown>), kanderProjectId: projectId }
          : { kanderProjectId: projectId };
      window.history.replaceState(nextState, "", target);
    }
    lastAllowedHash = target;
    notifyRouteListeners();
    return;
  }
  window.location.hash = target;
}

export function closeTaskRoute(): void {
  window.location.hash = "#/";
}

export function navigateIssue(number: number): void {
  window.location.hash = issueHash(number);
}

export function closeIssueRoute(): void {
  window.location.hash = ISSUES_PREFIX;
}
