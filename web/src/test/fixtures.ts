import actionsCn from "../../../internal/i18n/locales/actions/zh-CN.json";
import actionsEn from "../../../internal/i18n/locales/actions/en.json";
import actionsJa from "../../../internal/i18n/locales/actions/ja.json";
import webCn from "../../../internal/i18n/locales/web/zh-CN.json";
import webEn from "../../../internal/i18n/locales/web/en.json";
import webJa from "../../../internal/i18n/locales/web/ja.json";
import type { BoardResponse, Card, Meta, TaskDetail } from "../types";

export const PROJECT = "kander";
export const CSRF = "csrf-token-1";

const BUNDLES: Record<string, Record<string, string>> = {
  en: { ...webEn, ...actionsEn },
  cn: { ...webCn, ...actionsCn },
  ja: { ...webJa, ...actionsJa },
};

export function makeMeta(language = "en", overrides: Partial<Meta> = {}): Meta {
  return {
    active_project: { name: PROJECT, id: "p-1", root: "/work/kander" },
    server_url: "http://127.0.0.1:7979",
    language,
    supported_languages: ["cn", "en", "ja"],
    csrf_token: CSRF,
    theme_default: "auto",
    i18n: BUNDLES[language] ?? BUNDLES.en,
    capabilities: { events: true, start: true, move: true, focus: true, chat: true, history: true },
    ...overrides,
  };
}

export function makeCard(overrides: Partial<Card> & Pick<Card, "task_id" | "title" | "state">): Card {
  return { revision: 3, type: "Feature", task_group: "", owner: "", ...overrides };
}

export const ALPHA = makeCard({ task_id: "20261215-alpha-task", title: "Alpha backlog item", state: "backlog", revision: 4 });
export const BETA = makeCard({ task_id: "20261215-beta-task", title: "Beta grouped one", state: "todo", task_group: "20261215-demo-group" });
export const GAMMA = makeCard({ task_id: "20261215-gamma-task", title: "Gamma grouped two", state: "todo", task_group: "20261215-demo-group" });
export const DELTA = makeCard({
  task_id: "20261215-delta-task",
  title: "Delta running work",
  state: "working",
  difficulty: "frontier",
  risk: "critical",
  scale: "M",
  owner: "agy",
  execution_label: "agy@center5900",
  claim: { status: "active", client_id: "c1", host: "center5900", owner: "agy", generation: 1 },
  agent_status: { class: "working", status: "alive", runtime_state: "working", reason: "typing", valid: true },
});
export const EPSILON = makeCard({
  task_id: "20261215-epsilon-task",
  title: "Epsilon in review",
  state: "review",
  execution_label: "codex@lab470",
  claim: { status: "lapsed", client_id: "c2", host: "lab470", owner: "codex", generation: 2 },
  agent_status: { class: "lost", status: "stopped", runtime_state: "", reason: "gone", valid: true },
});
export const ZETA = makeCard({ task_id: "20261215-zeta-task", title: "Zeta finished", state: "done", result: "completed" });
export const ETA = makeCard({ task_id: "20261215-eta-task", title: "Eta archived", state: "archived" });
export const THETA = makeCard({ task_id: "20261215-theta-task", title: "Theta trashed", state: "trash" });

export const ACTIVE_CARDS = [ALPHA, BETA, GAMMA, DELTA, EPSILON, ZETA];
export const ARCHIVED_CARDS = [ETA, THETA];

export function makeBoard(tasks: Card[], overrides: Partial<BoardResponse> = {}): BoardResponse {
  return {
    project: PROJECT,
    cursor: "cursor-1",
    observed_at: "2026-12-15T10:00:00Z",
    include_archived: false,
    trash_count: 1,
    archived_count: 7,
    tasks,
    ...overrides,
  };
}

export function makeDetail(card: Card, overrides: Partial<TaskDetail> = {}): TaskDetail {
  return {
    ...card,
    html: "<h2>Spec heading</h2><p>Spec body text</p>",
    text: "## Spec heading\n\nSpec body text",
    documents: [
      { path: "spec.md", label: "spec.md" },
      { path: "plan.md", label: "plan.md" },
      { path: "source/github-issue.json", label: "source/github-issue.json" },
    ],
    decisions: [
      { id: "d1", kind: "human", created_at: "2026-12-14T08:00:00Z", question: "Ship it?", answer: "Yes, ship", recorded_by: "dualface" },
      { id: "d2", kind: "leader", created_at: "2026-12-14T09:00:00Z", reason: "Scope trimmed" },
    ],
    available_actions: ["start", "pick", "archive", "trash", "focus"],
    ...overrides,
  };
}
