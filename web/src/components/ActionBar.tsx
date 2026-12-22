import type { ActionName, TaskDetail } from "../types";
import type { IconName } from "../ui";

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

const SECONDARY_ORDER: Record<ActionName, number> = {
  pick: 0,
  backlog: 1,
  start: 2,
  talk: 3,
  focus: 4,
  archive: 5,
  trash: 6,
};

const ACTION_LABEL_KEYS: Record<ActionName, string> = {
  start: "web.detail_act_start",
  talk: "web.detail_act_talk",
  focus: "web.detail_act_focus",
  pick: "web.detail_act_pick",
  backlog: "web.detail_act_backlog",
  archive: "web.detail_act_archive",
  trash: "web.detail_act_trash",
};

const ACTION_ICONS: Record<ActionName, IconName> = {
  start: "play",
  talk: "chat",
  focus: "window",
  pick: "arrow-right",
  backlog: "back",
  archive: "archive",
  trash: "trash",
};

export interface SplitActionsResult {
  primary: ActionName | null;
  secondary: ActionName[];
}

export function visibleActions(detail: TaskDetail, capabilities: Record<string, boolean>): ActionName[] {
  return detail.available_actions.filter((name): name is ActionName => KNOWN.has(name) && capabilities[CAPABILITY[name as ActionName]] !== false);
}

export function splitActions(state: string, actions: readonly ActionName[]): SplitActionsResult {
  let primary: ActionName | null = null;
  if (state === "backlog" || state === "todo") {
    if (actions.includes("start")) {
      primary = "start";
    } else if (actions.includes("talk")) {
      primary = "talk";
    }
  } else if (actions.includes("focus")) {
    primary = "focus";
  }

  const seen = new Set<ActionName>();
  const secondary: ActionName[] = [];
  for (const action of actions) {
    if (action === primary || seen.has(action)) {
      continue;
    }
    seen.add(action);
    secondary.push(action);
  }
  secondary.sort((a, b) => SECONDARY_ORDER[a] - SECONDARY_ORDER[b]);
  return { primary, secondary };
}

export function actionLabelKey(action: ActionName): string {
  return ACTION_LABEL_KEYS[action];
}

export function actionIcon(action: ActionName): IconName {
  return ACTION_ICONS[action];
}
