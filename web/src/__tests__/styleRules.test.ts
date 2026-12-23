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

interface ParsedStyleRule {
  selectors: string[];
  declarations: string;
  atRules: string[];
}

function parseStyleRules(css: string): ParsedStyleRule[] {
  const withoutKeyframes = css.replace(/@keyframes\s+[^{]+\{(?:[^{}]*\{[^{}]*\})*[^{}]*\}/g, "");
  const rules: ParsedStyleRule[] = [];

  function walk(input: string, atRules: string[]): void {
    let cursor = 0;
    while (cursor < input.length) {
      while (cursor < input.length && /\s/.test(input[cursor])) {
        cursor += 1;
      }
      if (cursor >= input.length) {
        break;
      }
      const openIdx = input.indexOf("{", cursor);
      if (openIdx === -1) {
        break;
      }
      const prelude = input.slice(cursor, openIdx).trim();
      const body = sliceBalanced(input, openIdx, "{", "}");
      cursor = openIdx + body.length + 2;
      if (
        prelude.startsWith("@media") ||
        prelude.startsWith("@supports") ||
        prelude.startsWith("@layer") ||
        prelude.startsWith("@container") ||
        prelude.startsWith("@scope") ||
        prelude.startsWith("@starting-style")
      ) {
        walk(body, [...atRules, prelude.replace(/\s+/g, " ")]);
      } else if (prelude.startsWith("@")) {
        continue;
      } else if (prelude !== "") {
        const selectors = prelude
          .split(",")
          .map((sel) => sel.trim().replace(/\s+/g, " "))
          .filter((sel) => sel !== "");
        rules.push({ selectors, declarations: body, atRules });
      }
    }
  }

  walk(withoutKeyframes, []);
  return rules;
}

function extractCssClasses(css: string): string[] {
  const classes = new Set<string>();
  for (const rule of parseStyleRules(css)) {
    for (const selector of rule.selectors) {
      const cleaned = selector.replace(/\[[^\]]*\]/g, "");
      for (const match of cleaned.matchAll(/\.([a-zA-Z_-][a-zA-Z0-9_-]*)/g)) {
        classes.add(match[1]);
      }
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

  it("uses one equal-width rule for all board columns and --radius-card for cards, skeletons, and empty boxes", () => {
    const boardCss = styles["board.css"] ?? "";
    expect(boardCss).not.toContain(".column-is-empty");
    expect(boardCss).not.toContain(".column-has-cards");
    expect(boardCss).not.toContain("--size-board-column-empty");

    const boardRules = parseStyleRules(boardCss);
    const columnDecls = boardRules
      .filter((r) => r.atRules.length === 0 && r.selectors.includes(".column"))
      .map((r) => r.declarations)
      .join("\n");
    expect(columnDecls).toMatch(/flex\s*:\s*1\s+0\s+var\(--size-board-column-min\)/);
    expect(columnDecls).toMatch(/min-width\s*:\s*var\(--size-board-column-min\)/);

    for (const selector of [".card-tile", ".skeleton-card", ".column-empty-box"]) {
      const decls = boardRules
        .filter((r) => r.atRules.length === 0 && r.selectors.includes(selector))
        .map((r) => r.declarations)
        .join("\n");
      expect(decls, `${selector} border-radius`).toMatch(/border-radius\s*:\s*var\(--radius-card\)/);
    }
  });

  it("covers every overflow auto/scroll selector and textarea with fine-pointer and @supports-guarded scrollbar rules", () => {
    const mainSource = allSources["../main.tsx"] ?? "";
    const cssImports = [...mainSource.matchAll(/import\s+["']\.\/styles\/([^"']+)["'];/g)].map((m) => m[1]);
    expect(cssImports.at(-1)).toBe("scrollbar.css");

    const scrollbarCss = styles["scrollbar.css"] ?? "";
    expect(scrollbarCss).toMatch(/@property\s+--scrollbar-thumb\s*\{[^}]*syntax:\s*"<color>"[^}]*inherits:\s*true[^}]*initial-value:\s*transparent/s);

    const overflowDeclRe = /\boverflow(?:-[xy])?\s*:\s*[^;}]*\b(?:auto|scroll)\b/;
    const collectOverflowSelectors = (css: string): string[] => {
      const found: string[] = [];
      for (const rule of parseStyleRules(css)) {
        if (overflowDeclRe.test(rule.declarations)) {
          for (const sel of rule.selectors) {
            if (sel !== ".board-chips") {
              found.push(sel);
            }
          }
        }
      }
      return found;
    };

    expect(collectOverflowSelectors(".board-note {\n  overflow: hidden\n    auto;\n}")).toEqual([".board-note"]);
    expect(collectOverflowSelectors(".board-note {\n  overflow: hidden;\n  width: auto;\n}")).toEqual([]);
    expect(
      collectOverflowSelectors(
        "@container (max-width: 320px) {\n  .column-empty-box {\n    max-height: 120px;\n    overflow-y: auto;\n  }\n}",
      ),
    ).toEqual([".column-empty-box"]);

    const overflowSelectors = new Set<string>();
    for (const css of Object.values(styles)) {
      for (const sel of collectOverflowSelectors(css)) {
        overflowSelectors.add(sel);
      }
    }
    overflowSelectors.add("textarea");

    const FINE_POINTER_MEDIA = "@media (hover: hover) and (pointer: fine) and (forced-colors: none)";
    const SUPPORTS_WEBKIT = "@supports selector(::-webkit-scrollbar)";
    const SUPPORTS_NOT_WEBKIT = "@supports not selector(::-webkit-scrollbar)";

    const scrollbarRules = parseStyleRules(scrollbarCss);
    const fineOnlyRules = scrollbarRules.filter(
      (r) => r.atRules.length === 1 && r.atRules[0] === FINE_POINTER_MEDIA,
    );
    expect(
      fineOnlyRules.some(
        (r) =>
          r.selectors.includes(".board") &&
          /padding-right\s*:\s*var\(--space-14\)/.test(r.declarations) &&
          /margin-right\s*:\s*calc\(var\(--space-14\)\s*\*\s*-1\)/.test(r.declarations),
      ),
    ).toBe(true);
    expect(
      fineOnlyRules.some(
        (r) => r.selectors.includes(".column") && /container-type\s*:\s*inline-size/.test(r.declarations),
      ),
    ).toBe(true);
    expect(
      fineOnlyRules.some(
        (r) =>
          r.selectors.includes(".column-body") &&
          /margin-right\s*:\s*calc\(var\(--space-14\)\s*\*\s*-1\)/.test(r.declarations),
      ),
    ).toBe(true);
    expect(
      fineOnlyRules.some(
        (r) =>
          r.selectors.includes(".column-body > *") &&
          /width\s*:\s*100cqi/.test(r.declarations) &&
          /max-width\s*:\s*100%/.test(r.declarations),
      ),
    ).toBe(true);
    const webkitBase = new Set<string>();
    const webkitVisible = new Set<string>();
    const webkitBar = new Set<string>();
    const webkitThumb = new Set<string>();
    const webkitThumbHover = new Set<string>();
    const webkitThumbActive = new Set<string>();
    const firefoxBase = new Set<string>();
    const firefoxVisible = new Set<string>();

    for (const rule of scrollbarRules) {
      const inFine = rule.atRules.includes(FINE_POINTER_MEDIA);
      const inWebkit = rule.atRules.includes(SUPPORTS_WEBKIT);
      const inNotWebkit = rule.atRules.includes(SUPPORTS_NOT_WEBKIT);

      if (/\bscrollbar-width\s*:\s*thin\b/.test(rule.declarations) || /\bscrollbar-color\s*:/.test(rule.declarations)) {
        expect(inFine && inNotWebkit, `standard scrollbar rule must be inside fine-pointer + @supports not webkit: ${rule.selectors.join(", ")}`).toBe(true);
      }

      for (const sel of rule.selectors) {
        if (sel.includes("::-webkit-scrollbar") && !sel.startsWith(".board-chips")) {
          expect(inFine && inWebkit, `webkit scrollbar rule must be inside fine-pointer + @supports webkit: ${sel}`).toBe(true);
        }
      }

      if (inFine && inWebkit) {
        if (/--scrollbar-thumb\s*:\s*var\(--clear\)/.test(rule.declarations)) {
          for (const sel of rule.selectors) {
            webkitBase.add(sel);
          }
        }
        if (/--scrollbar-thumb\s*:\s*var\(--handle\)/.test(rule.declarations)) {
          for (const sel of rule.selectors) {
            webkitVisible.add(sel);
          }
        }
        for (const sel of rule.selectors) {
          if (sel.endsWith("::-webkit-scrollbar")) {
            webkitBar.add(sel.slice(0, -"::-webkit-scrollbar".length));
          } else if (sel.endsWith("::-webkit-scrollbar-thumb")) {
            webkitThumb.add(sel.slice(0, -"::-webkit-scrollbar-thumb".length));
          } else if (sel.endsWith("::-webkit-scrollbar-thumb:hover")) {
            webkitThumbHover.add(sel.slice(0, -"::-webkit-scrollbar-thumb:hover".length));
          } else if (sel.endsWith("::-webkit-scrollbar-thumb:active")) {
            webkitThumbActive.add(sel.slice(0, -"::-webkit-scrollbar-thumb:active".length));
          }
        }
      }

      if (inFine && inNotWebkit) {
        if (/\bscrollbar-width\s*:\s*thin\b/.test(rule.declarations)) {
          for (const sel of rule.selectors) {
            firefoxBase.add(sel);
          }
        }
        if (/scrollbar-color\s*:\s*var\(--handle\)/.test(rule.declarations)) {
          for (const sel of rule.selectors) {
            firefoxVisible.add(sel);
          }
        }
      }
    }

    for (const sel of overflowSelectors) {
      expect(webkitBase.has(sel), `missing webkit base scrollbar rule for ${sel}`).toBe(true);
      expect(webkitVisible.has(`${sel}:hover`), `missing webkit :hover scrollbar rule for ${sel}`).toBe(true);
      expect(webkitVisible.has(`${sel}[data-scrolling]`), `missing webkit [data-scrolling] scrollbar rule for ${sel}`).toBe(true);
      expect(webkitBar.has(sel), `missing ::-webkit-scrollbar rule for ${sel}`).toBe(true);
      expect(webkitThumb.has(sel), `missing ::-webkit-scrollbar-thumb rule for ${sel}`).toBe(true);
      expect(webkitThumbHover.has(sel), `missing ::-webkit-scrollbar-thumb:hover rule for ${sel}`).toBe(true);
      expect(webkitThumbActive.has(sel), `missing ::-webkit-scrollbar-thumb:active rule for ${sel}`).toBe(true);
      expect(firefoxBase.has(sel), `missing firefox base scrollbar rule for ${sel}`).toBe(true);
      expect(firefoxVisible.has(`${sel}:hover`), `missing firefox :hover scrollbar rule for ${sel}`).toBe(true);
      expect(firefoxVisible.has(`${sel}[data-scrolling]`), `missing firefox [data-scrolling] scrollbar rule for ${sel}`).toBe(true);
    }

    const chipRules = scrollbarRules.filter((r) => r.atRules.length === 0);
    expect(chipRules.some((r) => r.selectors.includes(".board-chips") && /scrollbar-width\s*:\s*none/.test(r.declarations))).toBe(true);
    expect(chipRules.some((r) => r.selectors.includes(".board-chips::-webkit-scrollbar") && /display\s*:\s*none/.test(r.declarations))).toBe(true);
  });
});
