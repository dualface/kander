import actionsCn from "../../../internal/i18n/locales/actions/zh-CN.json";
import actionsEn from "../../../internal/i18n/locales/actions/en.json";
import actionsJa from "../../../internal/i18n/locales/actions/ja.json";
import actionsKo from "../../../internal/i18n/locales/actions/ko.json";
import actionsTw from "../../../internal/i18n/locales/actions/zh-TW.json";
import webCn from "../../../internal/i18n/locales/web/zh-CN.json";
import webEn from "../../../internal/i18n/locales/web/en.json";
import webJa from "../../../internal/i18n/locales/web/ja.json";
import webKo from "../../../internal/i18n/locales/web/ko.json";
import webTw from "../../../internal/i18n/locales/web/zh-TW.json";
import type { BoardResponse, Card, Meta, TaskDetail } from "../types";
import type { OptionField, OptionScope, OptionsCatalog } from "../typesSettings";

export const PROJECT = "kander";
export const CSRF = "csrf-token-1";

const BUNDLES: Record<string, Record<string, string>> = {
  en: { ...webEn, ...actionsEn },
  cn: { ...webCn, ...actionsCn },
  tw: { ...webTw, ...actionsTw },
  ja: { ...webJa, ...actionsJa },
  ko: { ...webKo, ...actionsKo },
};

export function makeMeta(language = "en", overrides: Partial<Meta> = {}): Meta {
  return {
    active_project: { name: PROJECT, id: "p-1", root: "/work/kander" },
    server_url: "http://127.0.0.1:7979",
    language,
    supported_languages: ["cn", "tw", "en", "ja", "ko"],
    csrf_token: CSRF,
    theme_default: "auto",
    i18n: BUNDLES[language] ?? BUNDLES.en,
    capabilities: { events: true, start: true, move: true, focus: true, chat: true, history: true },
    ...overrides,
  };
}

export function makeCard(overrides: Partial<Card> & Pick<Card, "task_id" | "title" | "state">): Card {
  return { revision: 3, type: "Feature", owner: "", ...overrides };
}

export const ALPHA = makeCard({ task_id: "20261215-alpha-task", title: "Alpha backlog item", state: "backlog", revision: 4 });
export const BETA = makeCard({ task_id: "20261215-beta-task", title: "Beta one", state: "todo" });
export const GAMMA = makeCard({ task_id: "20261215-gamma-task", title: "Gamma two", state: "todo" });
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

export const LOCALE_BUNDLES = BUNDLES;

export function makeFullOptionsCatalog(scope: OptionScope = "project", overrides: Partial<OptionsCatalog> = {}): OptionsCatalog {
  const isProject = scope === "project";
  const baseSource = isProject ? "inherited" : "global";
  const tiers = ["frontier", "hard", "standard", "routine"] as const;
  const executionFields: OptionField[] = [];
  for (const tier of tiers) {
    executionFields.push(
      {
        id: `execution.agent.${tier}`,
        section: "execution",
        type: "enum",
        value: tier === "frontier" || tier === "hard" ? "claude" : "codex",
        choices: [
          { value: "claude", label: "Claude" },
          { value: "codex", label: "Codex" },
          { value: "agyc", label: "AGY" },
        ],
        source: tier === "hard" && isProject ? "project" : baseSource,
        policy_backed: false,
        overridden: tier === "hard" && isProject,
        target: { tier },
      },
      {
        id: `execution.model.${tier}`,
        section: "execution",
        type: "string",
        value: tier === "frontier" || tier === "hard" ? "opus" : "gpt-5.4",
        choices: [
          { value: "opus", label: "opus" },
          { value: "sonnet", label: "sonnet" },
          { value: "gpt-5.4", label: "gpt-5.4" },
        ],
        allow_custom: true,
        source: baseSource,
        policy_backed: false,
        overridden: false,
        target: { tier, agent: tier === "frontier" || tier === "hard" ? "claude" : "codex" },
      },
      {
        id: `execution.effort.${tier}`,
        section: "execution",
        type: "string",
        value: tier === "frontier" ? "xhigh" : "high",
        choices: [
          { value: "medium", label: "medium" },
          { value: "high", label: "high" },
          { value: "xhigh", label: "xhigh" },
        ],
        allow_custom: true,
        source: baseSource,
        policy_backed: false,
        overridden: false,
        target: { tier, agent: tier === "frontier" || tier === "hard" ? "claude" : "codex" },
      },
    );
  }
  executionFields.push(
    {
      id: "chat.agent",
      section: "execution",
      type: "enum",
      value: "claude",
      choices: [
        { value: "claude", label: "Claude" },
        { value: "codex", label: "Codex" },
      ],
      source: baseSource,
      policy_backed: false,
      overridden: false,
    },
    {
      id: "chat.model",
      section: "execution",
      type: "string",
      value: "opus",
      choices: [
        { value: "opus", label: "opus" },
        { value: "sonnet", label: "sonnet" },
      ],
      allow_custom: true,
      source: baseSource,
      policy_backed: false,
      overridden: false,
      target: { agent: "claude" },
    },
    {
      id: "chat.effort",
      section: "execution",
      type: "string",
      value: "high",
      choices: [
        { value: "medium", label: "medium" },
        { value: "high", label: "high" },
      ],
      allow_custom: true,
      source: baseSource,
      policy_backed: false,
      overridden: false,
      target: { agent: "claude" },
    },
    {
      id: "launcher",
      section: "execution",
      type: "enum",
      value: "auto",
      choices: [
        { value: "auto", label: "auto" },
        { value: "tmux", label: "tmux" },
        { value: "herdr-core", label: "herdr-core" },
      ],
      source: baseSource,
      policy_backed: false,
      overridden: false,
    },
    {
      id: "auto_dismiss",
      section: "execution",
      type: "bool",
      value: true,
      source: baseSource,
      policy_backed: false,
      overridden: false,
    },
    {
      id: "extended_launch_timeouts",
      section: "execution",
      type: "bool",
      value: false,
      source: isProject ? "project" : "global",
      policy_backed: false,
      overridden: isProject,
    },
  );
  if (!isProject) {
    executionFields.push({
      id: "executor_code_mode",
      section: "execution",
      type: "bool",
      value: false,
      source: "global",
      policy_backed: false,
      overridden: false,
    });
  }

  return {
    scope,
    project: PROJECT,
    policy_backed: isProject,
    policy_revision: isProject ? 3 : 0,
    policy: { bound: isProject, backed: isProject, revision: isProject ? 3 : 0 },
    files: {
      global: "/home/u/.config/kander/config.json",
      project: "/work/kander/.kander-config.json",
      project_exists: true,
    },
    sections: [
      {
        id: "interface",
        has_overrides: false,
        fields: [
          {
            id: "language",
            section: "interface",
            type: "enum",
            value: "en",
            choices: [
              { value: "en", label: "English" },
              { value: "cn", label: "简体中文" },
              { value: "tw", label: "繁體中文" },
              { value: "ja", label: "日本語" },
              { value: "ko", label: "한국어" },
            ],
            source: baseSource,
            policy_backed: false,
            overridden: false,
          },
          {
            id: "agent_language",
            section: "interface",
            type: "enum",
            value: "en",
            choices: [
              { value: "en", label: "English" },
              { value: "ja", label: "日本語" },
              { value: "zh-CN", label: "简体中文" },
            ],
            source: isProject ? "policy" : "global",
            policy_backed: isProject,
            overridden: false,
          },
        ],
      },
      {
        id: "execution",
        has_overrides: isProject,
        fields: executionFields,
      },
      {
        id: "review",
        has_overrides: false,
        fields: [
          {
            id: "review.mode.large",
            section: "review",
            type: "enum",
            value: "separate",
            choices: [
              { value: "separate", label: "separate" },
              { value: "combined", label: "combined" },
            ],
            source: baseSource,
            policy_backed: false,
            overridden: false,
            target: { scale: "large" },
          },
          {
            id: "review.reviewer.large.PMQA",
            section: "review",
            type: "enum",
            value: "codex",
            choices: [
              { value: "codex", label: "Codex" },
              { value: "claude", label: "Claude" },
            ],
            source: baseSource,
            policy_backed: false,
            overridden: false,
            target: { scale: "large", role: "PMQA" },
          },
          {
            id: "review.model.large.PMQA",
            section: "review",
            type: "string",
            value: "gpt-5.4",
            choices: [
              { value: "gpt-5.4", label: "gpt-5.4" },
              { value: "opus", label: "opus" },
            ],
            allow_custom: true,
            source: baseSource,
            policy_backed: false,
            overridden: false,
            target: { scale: "large", role: "PMQA", agent: "codex" },
          },
          {
            id: "review.effort.large.PMQA",
            section: "review",
            type: "string",
            value: "high",
            choices: [
              { value: "medium", label: "medium" },
              { value: "high", label: "high" },
            ],
            allow_custom: true,
            source: baseSource,
            policy_backed: false,
            overridden: false,
            target: { scale: "large", role: "PMQA", agent: "codex" },
          },
          {
            id: "review.reviewer.large.Security",
            section: "review",
            type: "enum",
            value: "codex",
            choices: [
              { value: "codex", label: "Codex" },
              { value: "claude", label: "Claude" },
            ],
            source: baseSource,
            policy_backed: false,
            overridden: false,
            target: { scale: "large", role: "Security" },
          },
          {
            id: "review.model.large.Security",
            section: "review",
            type: "string",
            value: "gpt-5.4",
            choices: [{ value: "gpt-5.4", label: "gpt-5.4" }],
            allow_custom: true,
            source: baseSource,
            policy_backed: false,
            overridden: false,
            target: { scale: "large", role: "Security", agent: "codex" },
          },
          {
            id: "review.effort.large.Security",
            section: "review",
            type: "string",
            value: "medium",
            choices: [{ value: "medium", label: "medium" }],
            allow_custom: true,
            source: baseSource,
            policy_backed: false,
            overridden: false,
            target: { scale: "large", role: "Security", agent: "codex" },
          },
          {
            id: "review.mode.small",
            section: "review",
            type: "enum",
            value: "combined",
            choices: [
              { value: "separate", label: "separate" },
              { value: "combined", label: "combined" },
            ],
            source: baseSource,
            policy_backed: false,
            overridden: false,
            target: { scale: "small" },
          },
          {
            id: "review.reviewer.small.PMQA+Security",
            section: "review",
            type: "enum",
            value: "codex",
            choices: [
              { value: "codex", label: "Codex" },
              { value: "claude", label: "Claude" },
            ],
            source: baseSource,
            policy_backed: false,
            overridden: false,
            target: { scale: "small", role: "PMQA+Security" },
          },
          {
            id: "review.model.small.PMQA+Security",
            section: "review",
            type: "string",
            value: "gpt-5.4",
            choices: [{ value: "gpt-5.4", label: "gpt-5.4" }],
            allow_custom: true,
            source: baseSource,
            policy_backed: false,
            overridden: false,
            target: { scale: "small", role: "PMQA+Security", agent: "codex" },
          },
          {
            id: "review.effort.small.PMQA+Security",
            section: "review",
            type: "string",
            value: "medium",
            choices: [{ value: "medium", label: "medium" }],
            allow_custom: true,
            source: baseSource,
            policy_backed: false,
            overridden: false,
            target: { scale: "small", role: "PMQA+Security", agent: "codex" },
          },
        ],
      },
      {
        id: "review_stages",
        has_overrides: false,
        fields: [
          {
            id: "review_stages.large.PMQA",
            section: "review_stages",
            type: "enum",
            value: "required",
            choices: [
              { value: "auto", label: "auto" },
              { value: "self", label: "self" },
              { value: "required", label: "required" },
              { value: "skip", label: "skip" },
            ],
            source: isProject ? "policy" : "global",
            policy_backed: isProject,
            overridden: false,
            target: { scale: "large", role: "PMQA" },
          },
          {
            id: "review_stages.large.Security",
            section: "review_stages",
            type: "enum",
            value: "skip",
            choices: [
              { value: "auto", label: "auto" },
              { value: "self", label: "self" },
              { value: "required", label: "required" },
              { value: "skip", label: "skip" },
            ],
            source: isProject ? "policy" : "global",
            policy_backed: isProject,
            overridden: false,
            target: { scale: "large", role: "Security" },
          },
          {
            id: "review_stages.small.PMQA",
            section: "review_stages",
            type: "enum",
            value: "auto",
            choices: [
              { value: "auto", label: "auto" },
              { value: "self", label: "self" },
              { value: "required", label: "required" },
              { value: "skip", label: "skip" },
            ],
            source: isProject ? "policy" : "global",
            policy_backed: isProject,
            overridden: false,
            target: { scale: "small", role: "PMQA" },
          },
          {
            id: "review_stages.small.Security",
            section: "review_stages",
            type: "enum",
            value: "skip",
            choices: [
              { value: "auto", label: "auto" },
              { value: "self", label: "self" },
              { value: "required", label: "required" },
              { value: "skip", label: "skip" },
            ],
            source: isProject ? "policy" : "global",
            policy_backed: isProject,
            overridden: false,
            target: { scale: "small", role: "Security" },
          },
        ],
      },
      {
        id: "workflow",
        has_overrides: false,
        fields: [
          {
            id: "git.branch_mode",
            section: "workflow",
            type: "enum",
            value: "main-only",
            choices: [
              { value: "main-develop", label: "main-develop" },
              { value: "main-only", label: "main-only" },
            ],
            source: isProject ? "policy" : "global",
            policy_backed: isProject,
            overridden: false,
          },
          {
            id: "issue.result_on_done",
            section: "workflow",
            type: "enum",
            value: "auto",
            choices: [
              { value: "auto", label: "auto" },
              { value: "ask", label: "ask" },
              { value: "off", label: "off" },
            ],
            source: isProject ? "policy" : "global",
            policy_backed: isProject,
            overridden: false,
          },
        ],
      },
    ],
    warnings: [],
    ignored: [{ path: "future_key", kind: "field" }],
    ...overrides,
  };
}

export function makeDetail(card: Card, overrides: Partial<TaskDetail> = {}): TaskDetail {
  return {
    ...card,
    text: "## GOAL\n\nSpec body text",
    sections: [
      { key: "GOAL", title: "GOAL", html: "<p>Spec body text</p>" },
      { key: "DISCUSSION", title: "DISCUSSION", html: "<p>Discussion notes</p>" },
    ],
    acceptance: { done: 0, total: 0 },
    prerequisites: [],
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
