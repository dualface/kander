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

function collectTokensFromChunk(chunk: string, tokens: Set<string>): void {
  const withoutInterpExpr = chunk.replace(/\$\{([^}]*)\}/g, (_all, inner: string) => ` ${inner} `);
  for (const match of withoutInterpExpr.matchAll(/["']([^"'\n]*)["']|`([^`\n]*)`/g)) {
    const raw = match[1] ?? match[2] ?? "";
    for (const part of raw.split(/[\s.,:>~+[\]()$?{}"'`]+/)) {
      if (/^[a-zA-Z_-][a-zA-Z0-9_-]*$/.test(part)) {
        tokens.add(part);
      }
    }
  }
}

function sliceBalanced(source: string, openIndex: number, openCh: string, closeCh: string): string {
  let depth = 1;
  let cursor = openIndex + 1;
  while (cursor < source.length && depth > 0) {
    if (source[cursor] === openCh) {
      depth += 1;
    } else if (source[cursor] === closeCh) {
      depth -= 1;
    }
    cursor += 1;
  }
  return source.slice(openIndex + 1, cursor - 1);
}

function extractClassCandidates(source: string): Set<string> {
  const tokens = new Set<string>();
  const attrRe = /\b(?:className|inputClassName)\s*=\s*(?:"([^"]*)"|'([^']*)'|\{)/g;
  for (const match of source.matchAll(attrRe)) {
    if (match[1] !== undefined || match[2] !== undefined) {
      const value = match[1] ?? match[2] ?? "";
      for (const part of value.split(/\s+/)) {
        if (/^[a-zA-Z_-][a-zA-Z0-9_-]*$/.test(part)) {
          tokens.add(part);
        }
      }
      continue;
    }
    const openIdx = (match.index ?? 0) + match[0].length - 1;
    collectTokensFromChunk(sliceBalanced(source, openIdx, "{", "}"), tokens);
  }

  for (const match of source.matchAll(/\b(?:const|let)\s+[a-zA-Z0-9_]*[Cc]lass(?:Name|es)?\s*=\s*([^;]+);/g)) {
    collectTokensFromChunk(match[1], tokens);
  }

  for (const match of source.matchAll(/\bfunction\s+[a-zA-Z0-9_]*Class\s*\([^)]*\)[^{]*\{/g)) {
    const openIdx = (match.index ?? 0) + match[0].length - 1;
    collectTokensFromChunk(sliceBalanced(source, openIdx, "{", "}"), tokens);
  }

  for (const match of source.matchAll(/\.className\s*=\s*([^;]+);/g)) {
    collectTokensFromChunk(match[1], tokens);
  }

  for (const match of source.matchAll(/\b(?:querySelector|querySelectorAll|closest)\s*(?:<[^>]*>)?\s*\(/g)) {
    const openIdx = (match.index ?? 0) + match[0].length - 1;
    collectTokensFromChunk(sliceBalanced(source, openIdx, "(", ")"), tokens);
  }

  return tokens;
}

function parseMediaRuleDecls(css: string, mediaQuery: string): Map<string, string[]> {
  const result = new Map<string, string[]>();
  const escaped = mediaQuery.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const mediaRe = new RegExp(`@media\\s*${escaped}\\s*\\{`, "g");
  for (const match of css.matchAll(mediaRe)) {
    let depth = 1;
    let cursor = (match.index ?? 0) + match[0].length;
    const start = cursor;
    while (cursor < css.length && depth > 0) {
      if (css[cursor] === "{") {
        depth += 1;
      } else if (css[cursor] === "}") {
        depth -= 1;
      }
      cursor += 1;
    }
    const body = css.slice(start, cursor - 1);
    for (const rule of body.matchAll(/([^{}]+)\{([^{}]+)\}/g)) {
      const selectors = rule[1].split(",").map((s) => s.trim());
      const decl = rule[2];
      for (const sel of selectors) {
        const list = result.get(sel) ?? [];
        list.push(decl);
        result.set(sel, list);
      }
    }
  }
  return result;
}

const usedClassTokens = extractClassCandidates(productionText);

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
      for (const match of text.matchAll(/font-size\s*:\s*([^;}\n]+)/g)) {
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
        if (!dynamicSet.has(className) && !usedClassTokens.has(className)) {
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

  it("enlarges small icon buttons and chips to 44px touch target size under 780px", () => {
    const tokensCss = styles["tokens.css"] ?? "";
    expect(tokensCss).toMatch(/--size-control:\s*44px;/);

    const uiRules = parseMediaRuleDecls(styles["ui.css"] ?? "", "(max-width: 779px)");
    const dialogRules = parseMediaRuleDecls(styles["dialog.css"] ?? "", "(max-width: 779px)");
    const combinedDecls = (selector: string): string =>
      [...(uiRules.get(selector) ?? []), ...(dialogRules.get(selector) ?? [])].join("\n");

    for (const selector of [".ui-chip-remove", ".ui-search-clear", ".ui-toast-dismiss", ".ui-icon-btn-sm"]) {
      const decls = combinedDecls(selector);
      expect(decls, `${selector} width`).toMatch(/width\s*:\s*var\(--size-control\)/);
      expect(decls, `${selector} height`).toMatch(/height\s*:\s*var\(--size-control\)/);
    }

    for (const selector of [
      ".ui-toast-action",
      ".ui-btn-sm",
      ".ui-chip",
      ".ui-segment",
      ".ui-disclosure-trigger",
      ".ui-search",
      ".ui-search-input",
      ".ui-select-custom-input",
    ]) {
      const decls = combinedDecls(selector);
      expect(decls, `${selector} min-height`).toMatch(/min-height\s*:\s*var\(--size-control\)/);
    }
  });
});
