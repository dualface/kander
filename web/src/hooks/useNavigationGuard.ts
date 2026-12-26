import { useCallback, useEffect, useRef, useState } from "react";
import type { OptionsController } from "../components/options/OptionsView";
import { isOptionSettingsSection } from "../components/settings/SettingsView";
import {
  currentHistoryIndex,
  ensureHistoryIndex,
  navigateSettings,
  navigateView,
  parseRoute,
  setHashChangeGuard,
  settingsHash,
  syncHistoryIndex,
} from "./useHashRoute";
import type { LayoutTier } from "./useLayoutTier";
import type { AppView, SettingsSection } from "../typesSettings";

export type PendingLeaveSource = "options" | "admin";

export type PendingLeave =
  | { kind: "nav"; source: PendingLeaveSource; view: AppView; section?: SettingsSection; focusSearch?: boolean }
  | { kind: "hash"; source: PendingLeaveSource; hash: string }
  | { kind: "history"; source: PendingLeaveSource; delta: number; targetIdx: number }
  | { kind: "project"; source: PendingLeaveSource; projectId: string }
  | { kind: "project-dest"; source: PendingLeaveSource; projectId: string; taskId?: string };

interface UseNavigationGuardArgs {
  view: AppView;
  taskId: string | null;
  issueNumber: number | null;
  settingsSection: SettingsSection;
  hasExplicitSettingsSection: boolean;
  layoutTier: LayoutTier;
  isReadOnly: boolean;
  selectedProjectId: string;
  applyProjectChange: (nextId: string) => void;
  applyProjectDestination: (nextId: string, nextTaskId?: string) => void;
  onRequestSearchFocus: () => void;
}

export function useNavigationGuard({
  view,
  taskId,
  issueNumber,
  settingsSection,
  hasExplicitSettingsSection,
  layoutTier,
  isReadOnly,
  selectedProjectId,
  applyProjectChange,
  applyProjectDestination,
  onRequestSearchFocus,
}: UseNavigationGuardArgs) {
  const [optionsDirty, setOptionsDirty] = useState(false);
  const [optionsDiscardTick, setOptionsDiscardTick] = useState(0);
  const [adminDirty, setAdminDirty] = useState(false);
  const [adminDiscardTick, setAdminDiscardTick] = useState(0);
  const [pendingLeave, setPendingLeave] = useState<PendingLeave | null>(null);
  const [leaveBusy, setLeaveBusy] = useState(false);
  const optionsControllerRef = useRef<OptionsController | null>(null);
  const layoutTierRef = useRef(layoutTier);
  const guardRef = useRef<{ source: PendingLeaveSource | null; section: SettingsSection; hash: string }>({
    source: null,
    section: "general",
    hash: settingsHash("general"),
  });
  const approvedHashRef = useRef<string | null>(null);
  const currentHistIdxRef = useRef<number>(0);
  const revertingToIdxRef = useRef<number | null>(null);
  const approvedHistoryIdxRef = useRef<number | null>(null);

  const settingsDetailActive = view === "settings" && (layoutTier !== "narrow" || hasExplicitSettingsSection);
  const currentlyInOptions = settingsDetailActive && isOptionSettingsSection(settingsSection);
  const currentlyInAdmin = settingsDetailActive && (settingsSection === "agents" || settingsSection === "hooks");
  const activeGuardSource: PendingLeaveSource | null =
    optionsDirty && currentlyInOptions ? "options" : adminDirty && currentlyInAdmin ? "admin" : null;

  layoutTierRef.current = layoutTier;
  guardRef.current = {
    source: activeGuardSource,
    section: settingsSection,
    hash: currentlyInOptions || currentlyInAdmin ? window.location.hash || settingsHash(settingsSection) : guardRef.current.hash,
  };

  useEffect(() => {
    currentHistIdxRef.current = ensureHistoryIndex(currentHistIdxRef.current);
  }, [view, taskId, issueNumber, settingsSection, hasExplicitSettingsSection]);

  useEffect(() => {
    const onPopState = () => {
      if (revertingToIdxRef.current !== null || approvedHistoryIdxRef.current !== null) {
        return;
      }
      if (guardRef.current.source !== null && window.location.hash !== guardRef.current.hash) {
        return;
      }
      const idx = currentHistoryIndex();
      if (idx !== null) {
        currentHistIdxRef.current = idx;
        syncHistoryIndex(idx);
      }
    };
    window.addEventListener("popstate", onPopState);
    return () => window.removeEventListener("popstate", onPopState);
  }, []);

  useEffect(() => {
    setHashChangeGuard(() => {
      const nextHash = window.location.hash;
      const nextIdx = currentHistoryIndex();
      if (revertingToIdxRef.current !== null && nextIdx === revertingToIdxRef.current) {
        revertingToIdxRef.current = null;
        return true;
      }
      if (approvedHistoryIdxRef.current !== null && nextIdx === approvedHistoryIdxRef.current) {
        approvedHistoryIdxRef.current = null;
        return false;
      }
      if (approvedHashRef.current !== null && approvedHashRef.current === nextHash) {
        approvedHashRef.current = null;
        return false;
      }
      const guard = guardRef.current;
      if (guard.source === null) {
        return false;
      }
      const nextRoute = parseRoute(nextHash);
      const staying =
        nextRoute.view === "settings" &&
        (layoutTierRef.current !== "narrow" || nextRoute.hasExplicitSettingsSection) &&
        (guard.source === "options" ? isOptionSettingsSection(nextRoute.settingsSection) : nextRoute.settingsSection === guard.section);
      if (staying) {
        return false;
      }
      if (nextIdx !== null && currentHistIdxRef.current > 0 && nextIdx !== currentHistIdxRef.current) {
        const delta = nextIdx - currentHistIdxRef.current;
        revertingToIdxRef.current = currentHistIdxRef.current;
        window.history.go(-delta);
        setPendingLeave({ kind: "history", source: guard.source, delta, targetIdx: nextIdx });
        return true;
      }
      window.history.replaceState(window.history.state, "", guard.hash);
      setPendingLeave({ kind: "hash", source: guard.source, hash: nextHash });
      return true;
    });
    return () => setHashChangeGuard(null);
  }, []);

  const performNavigation = useCallback((nextView: AppView, nextSection?: SettingsSection) => {
    if (nextView === "settings") {
      navigateSettings(nextSection);
      return;
    }
    navigateView(nextView);
  }, []);

  const requestNavigation = useCallback(
    (nextView: AppView, nextSection?: SettingsSection, focusSearch = false) => {
      if (nextView === "issues" && isReadOnly) {
        return;
      }
      if (
        nextView === view &&
        (nextView !== "issues" || issueNumber === null) &&
        (nextView !== "settings" ||
          ((nextSection ?? "general") === settingsSection && (nextSection !== undefined) === hasExplicitSettingsSection))
      ) {
        return;
      }
      const stayingInOptions =
        nextView === "settings" &&
        nextSection !== undefined &&
        isOptionSettingsSection(nextSection);
      if (optionsDirty && currentlyInOptions && !stayingInOptions) {
        setPendingLeave({ kind: "nav", source: "options", view: nextView, section: nextSection, focusSearch });
        return;
      }
      if (adminDirty && currentlyInAdmin) {
        setPendingLeave({ kind: "nav", source: "admin", view: nextView, section: nextSection, focusSearch });
        return;
      }
      performNavigation(nextView, nextSection);
      if (focusSearch) {
        onRequestSearchFocus();
      }
    },
    [
      view,
      issueNumber,
      settingsSection,
      hasExplicitSettingsSection,
      currentlyInOptions,
      currentlyInAdmin,
      isReadOnly,
      optionsDirty,
      adminDirty,
      performNavigation,
      onRequestSearchFocus,
    ],
  );

  const handleSelectSidebarView = useCallback(
    (nextView: AppView) => {
      if (nextView === "settings") {
        requestNavigation("settings", layoutTier === "narrow" ? undefined : "general");
        return;
      }
      requestNavigation(nextView);
    },
    [layoutTier, requestNavigation],
  );

  const handleProjectChange = useCallback(
    (nextId: string) => {
      if (view === "projects" || view === "inflight") {
        applyProjectDestination(nextId);
        return;
      }
      if (nextId === selectedProjectId) {
        return;
      }
      if (optionsDirty && currentlyInOptions) {
        setPendingLeave({ kind: "project", source: "options", projectId: nextId });
        return;
      }
      applyProjectChange(nextId);
    },
    [view, selectedProjectId, optionsDirty, currentlyInOptions, applyProjectChange, applyProjectDestination],
  );

  const requestProjectDestination = useCallback(
    (nextId: string, nextTaskId?: string) => {
      if (optionsDirty && currentlyInOptions) {
        setPendingLeave({ kind: "project-dest", source: "options", projectId: nextId, taskId: nextTaskId });
        return;
      }
      if (adminDirty && currentlyInAdmin) {
        setPendingLeave({ kind: "project-dest", source: "admin", projectId: nextId, taskId: nextTaskId });
        return;
      }
      applyProjectDestination(nextId, nextTaskId);
    },
    [optionsDirty, currentlyInOptions, adminDirty, currentlyInAdmin, applyProjectDestination],
  );

  const executePendingLeave = useCallback(
    (pending: PendingLeave) => {
      if (pending.kind === "project") {
        applyProjectChange(pending.projectId);
        return;
      }
      if (pending.kind === "project-dest") {
        applyProjectDestination(pending.projectId, pending.taskId);
        return;
      }
      if (pending.kind === "history") {
        approvedHistoryIdxRef.current = pending.targetIdx;
        window.history.go(pending.delta);
        return;
      }
      if (pending.kind === "hash") {
        const targetHash = pending.hash || "#/";
        approvedHashRef.current = targetHash;
        window.location.hash = targetHash;
        return;
      }
      performNavigation(pending.view, pending.section);
      if (pending.focusSearch) {
        onRequestSearchFocus();
      }
    },
    [applyProjectChange, applyProjectDestination, performNavigation, onRequestSearchFocus],
  );

  const saveOptionsAndLeave = useCallback(async () => {
    if (pendingLeave === null) {
      return;
    }
    const next = pendingLeave;
    setLeaveBusy(true);
    const ok = (await optionsControllerRef.current?.save()) ?? false;
    setLeaveBusy(false);
    setPendingLeave(null);
    if (ok) {
      guardRef.current = { ...guardRef.current, source: null };
      setOptionsDirty(false);
      executePendingLeave(next);
    }
  }, [pendingLeave, executePendingLeave]);

  const discardOptionsAndLeave = useCallback(() => {
    if (pendingLeave === null) {
      return;
    }
    const next = pendingLeave;
    setPendingLeave(null);
    guardRef.current = { ...guardRef.current, source: null };
    setOptionsDirty(false);
    setOptionsDiscardTick((value) => value + 1);
    optionsControllerRef.current?.discard();
    executePendingLeave(next);
  }, [pendingLeave, executePendingLeave]);

  const discardAdminAndLeave = useCallback(() => {
    if (pendingLeave === null) {
      return;
    }
    const next = pendingLeave;
    setPendingLeave(null);
    guardRef.current = { ...guardRef.current, source: null };
    setAdminDirty(false);
    setAdminDiscardTick((value) => value + 1);
    executePendingLeave(next);
  }, [pendingLeave, executePendingLeave]);

  const cancelLeave = useCallback(() => {
    if (!leaveBusy) {
      setPendingLeave(null);
    }
  }, [leaveBusy]);

  return {
    optionsControllerRef,
    optionsDiscardTick,
    adminDiscardTick,
    setOptionsDirty,
    setAdminDirty,
    pendingLeave,
    leaveBusy,
    requestNavigation,
    requestProjectDestination,
    handleSelectSidebarView,
    handleProjectChange,
    saveOptionsAndLeave,
    discardOptionsAndLeave,
    discardAdminAndLeave,
    cancelLeave,
  };
}
