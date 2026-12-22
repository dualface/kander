import { describe, expect, it } from "vitest";

const rawStyles = import.meta.glob("../styles/[a-z0-9]*.css", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
const styles: Record<string, string> = Object.fromEntries(
  Object.entries(rawStyles).map(([path, text]) => [path.split("/").pop() ?? path, text]),
);
const allSources = import.meta.glob(
  [
    "../[a-zA-Z0-9_-]*.{ts,tsx}",
    "../[a-zA-Z0-9_-]*/[a-zA-Z0-9_-]*.{ts,tsx}",
    "../[a-zA-Z0-9_-]*/[a-zA-Z0-9_-]*/[a-zA-Z0-9_-]*.{ts,tsx}",
  ],
  { query: "?raw", import: "default", eager: true },
) as Record<string, string>;
const productionSources = Object.entries(allSources).filter(([path]) => !path.includes("__tests__") && !path.includes("/test/"));
const productionText = productionSources.map(([, text]) => text).join("\n");

const ALLOWED_FONT_SIZES = ["11", "12", "13", "15", "17", "24", "28", "34"] as const;

const DYNAMIC_CLASS_GROUPS: ReadonlyArray<{ prefix: string; names: readonly string[] }> = [
  { prefix: "agent-avatar-${", names: ["agent-avatar-sm", "agent-avatar-md", "agent-avatar-claude", "agent-avatar-codex", "agent-avatar-0", "agent-avatar-1", "agent-avatar-2", "agent-avatar-3", "agent-avatar-4", "agent-avatar-empty"] },
  { prefix: "card-status-${", names: ["card-status-running", "card-status-attention", "card-status-muted"] },
  { prefix: "detail-status-icon-${", names: ["detail-status-icon-running", "detail-status-icon-attention", "detail-status-icon-muted"] },
  { prefix: "doctor-level-${", names: ["doctor-level-ok", "doctor-level-warn", "doctor-level-error", "doctor-level-action", "doctor-level-note", "doctor-level-info"] },
  { prefix: "issue-state-${", names: ["issue-state-open", "issue-state-closed"] },
  { prefix: "option-meta-source-${", names: ["option-meta-source-project", "option-meta-source-policy"] },
  { prefix: "page-header-conn-${", names: ["page-header-conn-live", "page-header-conn-connecting", "page-header-conn-reconnecting"] },
  { prefix: "sidebar-tile-${", names: ["sidebar-tile-0", "sidebar-tile-1", "sidebar-tile-2", "sidebar-tile-3", "sidebar-tile-4"] },
  { prefix: "ui-btn-${", names: ["ui-btn-primary", "ui-btn-secondary", "ui-btn-soft", "ui-btn-danger", "ui-btn-text", "ui-btn-md", "ui-btn-sm"] },
  { prefix: "ui-icon-btn-${", names: ["ui-icon-btn-default", "ui-icon-btn-floating", "ui-icon-btn-primary", "ui-icon-btn-ghost", "ui-icon-btn-md", "ui-icon-btn-sm"] },
  { prefix: "ui-banner-${", names: ["ui-banner-info", "ui-banner-warning", "ui-banner-error", "ui-banner-success"] },
  { prefix: "ui-progress-${", names: ["ui-progress-accent", "ui-progress-success", "ui-progress-warning", "ui-progress-danger"] },
  { prefix: "ui-toast-${", names: ["ui-toast-success", "ui-toast-error"] },
];

function extractCssClasses(css: string): string[] {
  const withoutKeyframes = css.replace(/@keyframes\s+[^{]+\{(?:[^{}]*\{[^{}]*\})*[^{}]*\}/g, "");
  const selectors: string[] = [];
  let depth = 0;
  let token = "";
  let inMediaPrelude = false;

  for (let i = 0; i < withoutKeyframes.length; i += 1) {
    const ch = withoutKeyframes[i];
    if (ch === "{") {
      const trimmed = token.trim();
      if (trimmed.startsWith("@media") || trimmed.startsWith("@supports") || trimmed.startsWith("@layer")) {
        inMediaPrelude = true;
      } else if (depth === 0 || (depth === 1 && inMediaPrelude)) {
        selectors.push(trimmed);
      }
      depth += 1;
      token = "";
    } else if (ch === "}") {
      depth -= 1;
      if (depth === 0) {
        inMediaPrelude = false;
      }
      token = "";
    } else if (ch === ";" && depth > (inMediaPrelude ? 1 : 0)) {
      token = "";
    } else {
      token += ch;
    }
  }

  const classes = new Set<string>();
  for (const selector of selectors) {
    const cleaned = selector.replace(/\[[^\]]*\]/g, "");
    for (const match of cleaned.matchAll(/\.([a-zA-Z_-][a-zA-Z0-9_-]*)/g)) {
      classes.add(match[1]);
    }
  }
  return [...classes].sort();
}

function escapeRegExp(value: string): string {
  return value.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

function isClassUsedLiterally(className: string): boolean {
  const re = new RegExp(`["'\`\\s]${escapeRegExp(className)}(?=["'\`\\s])`);
  return re.test(productionText);
}

describe("style rules", () => {
  it("removes legacy m2.css and m3.css stylesheets and imports", () => {
    expect(styles["m2.css"]).toBeUndefined();
    expect(styles["m3.css"]).toBeUndefined();
    const mainSource = allSources["../main.tsx"] ?? "";
    expect(mainSource).not.toContain("m2.css");
    expect(mainSource).not.toContain("m3.css");
  });

  it("forbids raw color literals outside tokens.css and requires font-size tokens everywhere", () => {
    const tokensCss = styles["tokens.css"] ?? "";
    for (const size of ALLOWED_FONT_SIZES) {
      expect(tokensCss, `--font-size-${size}`).toMatch(new RegExp(`--font-size-${size}:\\s*${size}px;`));
    }

    const allowedTokenRe = new RegExp(`^var\\(--font-size-(?:${ALLOWED_FONT_SIZES.join("|")})\\)$`);
    for (const [name, text] of Object.entries(styles)) {
      if (name !== "tokens.css") {
        expect(text, `${name} hex color`).not.toMatch(/#[0-9a-fA-F]{3,8}\b/);
        expect(text, `${name} rgb/rgba/hsl/hsla`).not.toMatch(/\b(?:rgba?|hsla?)\s*\(/i);
      }
      for (const match of text.matchAll(/font-size\s*:\s*([^;]+);/g)) {
        const value = match[1].trim();
        expect(value, `${name}: font-size: ${value}`).toMatch(allowedTokenRe);
      }
    }
  });

  it("uses every CSS class declared under web/src/styles/ in production components", () => {
    const dynamicSet = new Set<string>();
    for (const group of DYNAMIC_CLASS_GROUPS) {
      expect(productionText, `dynamic prefix ${group.prefix}`).toContain(group.prefix);
      for (const name of group.names) {
        dynamicSet.add(name);
      }
    }

    const declaredAll = new Set<string>();
    const unused: string[] = [];
    for (const [file, css] of Object.entries(styles)) {
      for (const className of extractCssClasses(css)) {
        declaredAll.add(className);
        if (!dynamicSet.has(className) && !isClassUsedLiterally(className)) {
          unused.push(`${file}: .${className}`);
        }
      }
    }
    expect(unused).toEqual([]);

    const staleDynamic = [...dynamicSet].filter((name) => !declaredAll.has(name));
    expect(staleDynamic).toEqual([]);
  });

  it("forbids native <select> elements and character-graphic icons in production components", () => {
    const emojiRe = /\p{Extended_Pictographic}/u;
    const graphicGlyphRe = /[\u2500-\u25FF\u2600-\u27BF\u21BA\u21BB\u22EE\u22EF\u00D7]/;

    for (const [path, text] of productionSources) {
      expect(text, `${path} native <select>`).not.toMatch(/<select[\s>]/i);
      expect(text, `${path} emoji glyph`).not.toMatch(emojiRe);
      expect(text, `${path} character-graphic icon`).not.toMatch(graphicGlyphRe);
    }
  });

  it("enlarges small icon buttons and chips to touch target size under 780px", () => {
    const uiCss = styles["ui.css"] ?? "";
    const dialogCss = styles["dialog.css"] ?? "";
    const narrowBlocks = [...uiCss.matchAll(/@media\s*\(max-width:\s*779px\)\s*\{([\s\S]*?)\n\}/g), ...dialogCss.matchAll(/@media\s*\(max-width:\s*779px\)\s*\{([\s\S]*?)\n\}/g)]
      .map((m) => m[1])
      .join("\n");

    for (const selector of [".ui-chip-remove", ".ui-search-clear", ".ui-toast-dismiss", ".ui-toast-action", ".ui-icon-btn-sm", ".ui-btn-sm", ".ui-chip", ".ui-segment", ".ui-disclosure-trigger"]) {
      expect(narrowBlocks, `${selector} under max-width: 779px`).toContain(selector);
    }
  });
});
