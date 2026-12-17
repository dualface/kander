import { useEffect, useRef } from "react";
import { useI18n } from "../i18n";
import type { ActionName, TaskDetail } from "../types";

const CAPABILITY: Record<ActionName, string> = {
  start: "start",
  talk: "chat",
  focus: "focus",
  pick: "move",
  backlog: "move",
  archive: "move",
  trash: "move",
};

const KNOWN = new Set<string>(Object.keys(CAPABILITY));

export function visibleActions(detail: TaskDetail, capabilities: Record<string, boolean>): ActionName[] {
  return detail.available_actions.filter((name): name is ActionName => KNOWN.has(name) && capabilities[CAPABILITY[name as ActionName]] !== false);
}

interface ActionBarProps {
  detail: TaskDetail;
  capabilities: Record<string, boolean>;
  busy: ActionName | null;
  readOnly?: boolean;
  focusTick?: number;
  onAction: (action: ActionName) => void;
}

export function ActionBar({ detail, capabilities, busy, readOnly = false, focusTick = 0, onAction }: ActionBarProps) {
  const { t } = useI18n();
  const actions = visibleActions(detail, capabilities);
  const groupRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (focusTick > 0 && !readOnly) {
      groupRef.current?.querySelector<HTMLButtonElement>("button:not([disabled])")?.focus();
    }
  }, [focusTick, detail.task_id, readOnly]);

  return (
    <div className="actions-wrap">
      {detail.start_problem && (
        <p className="start-problem" role="note">
          <strong>{t("web.start_problem_title")}</strong> {detail.start_problem}
        </p>
      )}
      {actions.length === 0 ? (
        <p className="muted">{t("actions.none")}</p>
      ) : (
        <div ref={groupRef} className="actions" role="group" aria-label={t("actions.menu")}>
          {actions.map((name) => (
            <button key={name} type="button" className={name === "start" ? "button button-primary" : "button"} disabled={readOnly || busy !== null} aria-busy={busy === name} onClick={() => onAction(name)}>
              {t(name === "talk" ? "web.action_talk" : `actions.${name}`)}
            </button>
          ))}
        </div>
      )}
    </div>
  );
}
