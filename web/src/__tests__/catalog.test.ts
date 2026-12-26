import { describe, expect, it } from "vitest";
import actionsEn from "../../../internal/i18n/locales/actions/en.json";
import webCn from "../../../internal/i18n/locales/web/zh-CN.json";
import webEn from "../../../internal/i18n/locales/web/en.json";
import webJa from "../../../internal/i18n/locales/web/ja.json";
import webKo from "../../../internal/i18n/locales/web/ko.json";
import webTw from "../../../internal/i18n/locales/web/zh-TW.json";

const sources = import.meta.glob("../**/*.{ts,tsx}", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
const goWebSources = import.meta.glob("../../../internal/web/[a-z0-9_]*.go", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
const productionSources = Object.entries(sources).filter(([path]) => !path.includes("__tests__") && !path.includes("/test/"));
const productionText = productionSources.map(([, text]) => text).join("\n");

const DYNAMIC_WEB_KEYS: readonly string[] = [
  ...["backlog", "todo", "working", "handed_off", "review", "done", "archived", "trash"].map((name) => `web.col_${name}`),
  ...["difficulty", "risk", "scale"].map((name) => `web.badge_${name}`),
  ...["bug", "chore", "feature", "research"].map((name) => `web.type_${name}`),
  ...["routine", "standard", "hard", "frontier"].map((name) => `web.diff_${name}`),
  ...["low", "medium", "high", "critical"].map((name) => `web.risk_${name}`),
  ...["completed", "cancelled", "duplicate", "wontfix", "trashed"].map((name) => `web.result_${name}`),
  ...["start", "talk", "focus", "pick", "backlog", "archive", "trash"].map((name) => `web.detail_act_${name}`),
  ...["overview", "plan", "report", "request", "source_issue", "decisions", "activity"].map((name) => `web.tab_${name}`),
  ...["goal", "expected_outcome", "acceptance_criteria", "user_decisions", "summary", "threat_model", "out_of_scope", "discussion", "implementation", "reviews", "decisions", "contract_decisions", "confirmations"].map((name) => `web.sec_${name}`),
  ...["human", "leader"].map((name) => `web.decision_kind_${name}`),
  ...["question", "answer", "options", "recorded_by", "channel", "authorization", "reason"].map((name) => `web.decision_field_${name}`),
  ...["web", "cli", "pane", "notify"].map((name) => `web.decision_ch_${name}`),
  ...["connecting", "live", "reconnecting"].map((name) => `web.conn_${name}`),
  ...["cn", "tw", "en", "ja", "ko"].map((name) => `web.lang_${name}`),
  ...["light", "dark", "auto"].map((name) => `web.theme_${name}`),
  ...["board", "issues", "settings"].map((name) => `web.nav_${name}`),
  ...["general", "workflow", "extensions", "help"].map((name) => `web.settings_grp_${name}`),
  ...["general", "execution", "review", "workflow", "agents", "hooks", "doctor"].map((name) => `web.settings_sec_${name}`),
  ...["open", "closed", "all"].map((name) => `web.issues_state_${name}`),
  ...["import", "takeover", "refine", "result"].map((name) => `web.issues_act_${name}`),
  ...["import", "takeover", "refine", "result"].map((name) => `web.issues_dialog_${name}_title`),
  ...["takeover", "refine", "result"].map((name) => `web.issues_dialog_${name}_body`),
  ...["global", "project"].map((name) => `web.opt_scope_${name}`),
  ...["interface", "execution", "review", "review_stages", "workflow"].map((name) => `web.opt_sec_${name}`),
  ...["global", "project", "inherited", "policy"].map((name) => `web.opt_source_${name}`),
  ...["frontier", "hard", "standard", "routine"].map((name) => `web.opt_tier_${name}`),
  ...["large", "small"].map((name) => `web.opt_scale_${name}`),
  ...["agent", "model", "effort"].map((name) => `web.opt_lbl_${name}`),
  ...["reviewer", "model", "effort", "stage"].map((name) => `web.opt_lbl_review_${name}`),
  ...["separate", "combined"].map((name) => `web.opt_val_review_${name}`),
  ...["auto", "required", "self", "skip"].map((name) => `web.opt_val_stage_${name}`),
  ...["main_develop", "main_only"].map((name) => `web.opt_val_git_${name}`),
  ...["auto", "ask", "off"].map((name) => `web.opt_val_issue_${name}`),
  ...["auto", "foreground", "console"].map((name) => `web.opt_val_launcher_${name}`),
  ...["large", "small"].map((name) => `web.flow_scale_${name}`),
  ...["plan", "execute", "integrate", "done"].map((name) => `web.flow_step_${name}`),
  ...["ok", "warn", "error", "action", "note", "info"].map((name) => `web.doc_lvl_${name}`),
  ...["embedded", "global", "global_overrides_embedded"].map((name) => `web.agents_src_${name}`),
  ...["pass", "warn", "fail", "skip"].map((name) => `web.agents_step_${name}`),
  ...["all", "worker", "server"].map((name) => `web.hooks_scope_${name}`),
  ...["dead", "retry_wait", "pending", "running", "succeeded"].map((name) => `web.hooks_delivery_status_${name}`),
];

function readGoWebSources(): string {
  return Object.entries(goWebSources)
    .filter(([path]) => !path.endsWith("_test.go"))
    .map(([, text]) => text)
    .join("\n");
}

function placeholders(text: string): string[] {
  return [...text.matchAll(/\{\{\.V\d+\}\}/g)].map((match) => match[0]).sort();
}

describe("web catalogs", () => {
  it("have identical keys, non-empty values and identical placeholders", () => {
    const keys = Object.keys(webEn).sort();
    expect(Object.keys(webCn).sort()).toEqual(keys);
    expect(Object.keys(webTw).sort()).toEqual(keys);
    expect(Object.keys(webJa).sort()).toEqual(keys);
    expect(Object.keys(webKo).sort()).toEqual(keys);
    for (const key of keys) {
      for (const catalog of [webEn, webCn, webTw, webJa, webKo] as Record<string, string>[]) {
        expect(catalog[key].trim(), key).not.toBe("");
        expect(placeholders(catalog[key]), key).toEqual(placeholders((webEn as Record<string, string>)[key]));
      }
    }
  });

  it("only define web.* keys", () => {
    for (const key of Object.keys(webEn)) {
      expect(key.startsWith("web.")).toBe(true);
    }
  });

  it("define every key the sources use literally", () => {
    const known = new Set([...Object.keys(webEn), ...Object.keys(actionsEn)]);
    const used = new Set<string>();
    for (const [, text] of productionSources) {
      for (const match of text.matchAll(/["'`]((?:web|actions)\.[a-z_]+)["'`]/g)) {
        used.add(match[1]);
      }
    }
    expect(used.size).toBeGreaterThan(40);
    for (const key of used) {
      expect(known.has(key), key).toBe(true);
    }
  });

  it("define every dynamically built key", () => {
    const known = new Set([...Object.keys(webEn), ...Object.keys(actionsEn)]);
    const expected = [
      ...DYNAMIC_WEB_KEYS,
      ...["start", "focus", "pick", "backlog", "archive", "trash", "cancelled", "duplicate", "wontfix"].map((name) => `actions.${name}`),
    ];
    for (const key of expected) {
      expect(known.has(key), key).toBe(true);
    }
  });

  it("contain no unused web.* keys", () => {
    const goText = readGoWebSources();
    const combined = `${productionText}\n${goText}`;
    const dynamicSet = new Set(DYNAMIC_WEB_KEYS);
    const unused = Object.keys(webEn).filter((key) => {
      if (dynamicSet.has(key)) {
        return false;
      }
      return !combined.includes(`"${key}"`) && !combined.includes(`'${key}'`) && !combined.includes(`\`${key}\``);
    });
    expect(unused).toEqual([]);
  });
});

const styles = import.meta.glob("../styles/*.css", { query: "?raw", import: "default", eager: true }) as Record<string, string>;

describe("source hygiene", () => {
  it("keeps stylesheets free of comments", () => {
    expect(Object.keys(styles).length).toBeGreaterThanOrEqual(6);
    for (const [path, text] of Object.entries(styles)) {
      expect(text, path).not.toMatch(/\/\*/);
      expect(text.split("\n").length, path).toBeLessThan(1000);
    }
  });

  it("keeps hand-written files under 1000 lines and free of comments", () => {
    for (const [path, text] of Object.entries(sources)) {
      expect(text.split("\n").length, path).toBeLessThan(1000);
      expect(text, path).not.toMatch(/^\s*\/\//m);
      expect(text, path).not.toMatch(/\/\*/);
    }
  });
});
