import { describe, expect, it } from "vitest";
import tokensCss from "../styles/tokens.css?raw";

type RGBA = readonly [number, number, number, number];
type Mode = "light" | "dark";

const rawStyles = import.meta.glob("../styles/[a-z0-9]*.css", { query: "?raw", import: "default", eager: true }) as Record<string, string>;

function extractRootProps(css: string): Map<string, string> {
  const match = css.match(/:root\s*\{([^}]*)\}/);
  const props = new Map<string, string>();
  if (!match) {
    return props;
  }
  for (const item of match[1].matchAll(/(--[a-z0-9-]+)\s*:\s*([^;]+);/g)) {
    props.set(item[1], item[2].trim());
  }
  return props;
}

function splitLightDark(args: string): [string, string] | null {
  let depth = 0;
  for (let i = 0; i < args.length; i += 1) {
    const ch = args[i];
    if (ch === "(") {
      depth += 1;
    } else if (ch === ")") {
      depth -= 1;
    } else if (ch === "," && depth === 0) {
      return [args.slice(0, i).trim(), args.slice(i + 1).trim()];
    }
  }
  return null;
}

function resolveToken(props: Map<string, string>, name: string, mode: Mode): string {
  let raw = props.get(name);
  expect(raw, `missing token ${name}`).toBeDefined();
  let value = raw ?? "";
  while (value.startsWith("var(") && value.endsWith(")")) {
    const target = value.slice(4, -1).trim();
    value = props.get(target) ?? "";
  }
  if (value.startsWith("light-dark(") && value.endsWith(")")) {
    const pair = splitLightDark(value.slice("light-dark(".length, -1));
    expect(pair, `invalid light-dark for ${name}`).not.toBeNull();
    if (pair) {
      value = mode === "light" ? pair[0] : pair[1];
    }
  }
  return value;
}

function parseColor(value: string): RGBA {
  if (value.startsWith("#")) {
    const hex = value.slice(1);
    if (hex.length === 3) {
      return [
        parseInt(hex[0] + hex[0], 16),
        parseInt(hex[1] + hex[1], 16),
        parseInt(hex[2] + hex[2], 16),
        1,
      ];
    }
    if (hex.length === 6) {
      return [
        parseInt(hex.slice(0, 2), 16),
        parseInt(hex.slice(2, 4), 16),
        parseInt(hex.slice(4, 6), 16),
        1,
      ];
    }
  }
  const rgb = value.match(/^rgba?\(\s*([\d.]+)\s*,\s*([\d.]+)\s*,\s*([\d.]+)(?:\s*,\s*([\d.]+))?\s*\)$/i);
  if (rgb) {
    return [Number(rgb[1]), Number(rgb[2]), Number(rgb[3]), rgb[4] === undefined ? 1 : Number(rgb[4])];
  }
  throw new Error(`Unsupported color value: ${value}`);
}

function compositeOver(fg: RGBA, bg: RGBA): RGBA {
  const alpha = fg[3];
  return [
    fg[0] * alpha + bg[0] * (1 - alpha),
    fg[1] * alpha + bg[1] * (1 - alpha),
    fg[2] * alpha + bg[2] * (1 - alpha),
    1,
  ];
}

function relativeLuminance(color: RGBA): number {
  const channel = (value: number): number => {
    const s = value / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  };
  return 0.2126 * channel(color[0]) + 0.7152 * channel(color[1]) + 0.0722 * channel(color[2]);
}

function contrastRatio(a: RGBA, b: RGBA): number {
  const l1 = relativeLuminance(a);
  const l2 = relativeLuminance(b);
  return (Math.max(l1, l2) + 0.05) / (Math.min(l1, l2) + 0.05);
}

describe("token contrast ratios", () => {
  const props = extractRootProps(tokensCss);

  for (const mode of ["light", "dark"] as const) {
    it(`meets WCAG contrast minimums for text (>= 4.5:1) and icons (>= 3:1) in ${mode} mode`, () => {
      const color = (token: string, under?: RGBA): RGBA => {
        const parsed = parseColor(resolveToken(props, token, mode));
        if (parsed[3] < 1) {
          if (!under) {
            throw new Error(`Semi-transparent token ${token} requires a base background`);
          }
          return compositeOver(parsed, under);
        }
        return parsed;
      };

      const bgPage = color("--bg-page");
      const bgSurface = color("--bg-surface");
      const bgContent = color("--bg-content");
      const bgSidebar = color("--bg-sidebar");
      const fillSecondary = color("--fill-secondary");
      const fillFieldOnPage = color("--fill-field", bgPage);
      const fillFieldOnSurface = color("--fill-field", bgSurface);
      const bgElevatedOnPage = color("--bg-elevated", bgPage);
      const bgFloatingOnPage = color("--bg-floating", bgPage);
      const accentSoftOnSurface = color("--accent-soft", bgSurface);
      const accentSoftOnElevated = color("--accent-soft", bgElevatedOnPage);
      const accentSoftOnSidebar = color("--accent-soft", bgSidebar);
      const accentSoftOnPage = color("--accent-soft", bgPage);
      const attentionSoftOnSurface = color("--status-attention-soft", bgSurface);
      const attentionSoftOnPage = color("--status-attention-soft", bgPage);
      const failedSoftOnSurface = color("--status-failed-soft", bgSurface);
      const failedSoftOnPage = color("--status-failed-soft", bgPage);
      const onlineSoftOnSurface = color("--status-online-soft", bgSurface);
      const infoSoftOnSurface = color("--status-info-soft", bgSurface);
      const toastOnPage = color("--toast-bg", bgPage);

      const textPrimary = color("--text-primary");
      const textProse = color("--text-prose");
      const textSecondary = color("--text-secondary");
      const textOnFill = color("--text-on-fill");
      const iconDefault = color("--icon-default");
      const accent = color("--accent");
      const attention = color("--status-attention");
      const failed = color("--status-failed");
      const online = color("--status-online");
      const info = color("--status-info");

      const textPairs: ReadonlyArray<[string, RGBA, RGBA]> = [
        ["--text-primary on --bg-page", textPrimary, bgPage],
        ["--text-primary on --bg-surface", textPrimary, bgSurface],
        ["--text-primary on --bg-content", textPrimary, bgContent],
        ["--text-primary on --bg-sidebar", textPrimary, bgSidebar],
        ["--text-primary on --fill-secondary", textPrimary, fillSecondary],
        ["--text-primary on --fill-field/page", textPrimary, fillFieldOnPage],
        ["--text-primary on --fill-field/surface", textPrimary, fillFieldOnSurface],
        ["--text-primary on --accent-soft/surface", textPrimary, accentSoftOnSurface],
        ["--text-primary on --accent-soft/elevated", textPrimary, accentSoftOnElevated],
        ["--text-primary on --accent-soft/sidebar", textPrimary, accentSoftOnSidebar],
        ["--text-primary on --accent-soft/page", textPrimary, accentSoftOnPage],
        ["--text-primary on --status-attention-soft/surface", textPrimary, attentionSoftOnSurface],
        ["--text-primary on --status-attention-soft/page", textPrimary, attentionSoftOnPage],
        ["--text-primary on --status-online-soft/surface", textPrimary, onlineSoftOnSurface],
        ["--text-primary on --status-info-soft/surface", textPrimary, infoSoftOnSurface],
        ["--text-prose on --bg-content", textProse, bgContent],
        ["--text-prose on --bg-surface", textProse, bgSurface],
        ["--text-secondary on --bg-page", textSecondary, bgPage],
        ["--text-secondary on --bg-surface", textSecondary, bgSurface],
        ["--text-secondary on --bg-content", textSecondary, bgContent],
        ["--text-secondary on --bg-sidebar", textSecondary, bgSidebar],
        ["--text-secondary on --fill-secondary", textSecondary, fillSecondary],
        ["--text-on-fill on --accent", textOnFill, accent],
        ["--text-on-fill on --status-failed", textOnFill, failed],
        ["--text-on-fill on --status-attention", textOnFill, attention],
        ["--text-on-fill on --toast-bg/page", textOnFill, toastOnPage],
        ["--status-attention on --bg-surface", attention, bgSurface],
        ["--status-failed on --bg-surface", failed, bgSurface],
        ["--status-failed on --bg-content", failed, bgContent],
        ["--status-failed on --bg-page", failed, bgPage],
        ["--status-failed on --bg-sidebar", failed, bgSidebar],
        ["--status-failed on --fill-secondary", failed, fillSecondary],
        ["--status-failed on --status-failed-soft/surface", failed, failedSoftOnSurface],
        ["--status-failed on --status-failed-soft/page", failed, failedSoftOnPage],
        ["--accent on --bg-surface", accent, bgSurface],
        ["--accent on --bg-content", accent, bgContent],
        ["--accent on --bg-elevated/page", accent, bgElevatedOnPage],
        ["--status-online on --bg-surface", online, bgSurface],
        ["--status-online on --status-online-soft/surface", online, onlineSoftOnSurface],
        ["--status-info on --bg-surface", info, bgSurface],
        ["--status-info on --status-info-soft/surface", info, infoSoftOnSurface],
      ];

      for (const [label, fg, bg] of textPairs) {
        expect(contrastRatio(fg, bg), `${mode}: ${label}`).toBeGreaterThanOrEqual(4.5);
      }

      const iconPairs: ReadonlyArray<[string, RGBA, RGBA]> = [
        ["--icon-default on --bg-page", iconDefault, bgPage],
        ["--icon-default on --bg-surface", iconDefault, bgSurface],
        ["--icon-default on --bg-content", iconDefault, bgContent],
        ["--icon-default on --bg-sidebar", iconDefault, bgSidebar],
        ["--icon-default on --fill-secondary", iconDefault, fillSecondary],
        ["--icon-default on --bg-floating/page", iconDefault, bgFloatingOnPage],
        ["--accent icon on --bg-page", accent, bgPage],
        ["--accent icon on --fill-secondary", accent, fillSecondary],
        ["--accent icon on --bg-sidebar", accent, bgSidebar],
        ["--accent icon on --accent-soft/surface", accent, accentSoftOnSurface],
        ["--accent icon on --accent-soft/sidebar", accent, accentSoftOnSidebar],
        ["--accent icon on --accent-soft/page", accent, accentSoftOnPage],
        ["--status-attention icon on --bg-page", attention, bgPage],
        ["--status-attention icon on --bg-sidebar", attention, bgSidebar],
        ["--status-attention icon on --fill-secondary", attention, fillSecondary],
        ["--status-attention icon on --status-attention-soft/surface", attention, attentionSoftOnSurface],
        ["--status-attention icon on --status-attention-soft/page", attention, attentionSoftOnPage],
      ];

      for (const [label, fg, bg] of iconPairs) {
        expect(contrastRatio(fg, bg), `${mode}: ${label}`).toBeGreaterThanOrEqual(3);
      }
    });
  }

  it("never pairs --status-attention text directly with --status-attention-soft background in CSS rules", () => {
    for (const [path, css] of Object.entries(rawStyles)) {
      if (path.endsWith("tokens.css")) {
        continue;
      }
      for (const match of css.matchAll(/\{([^{}]+)\}/g)) {
        const block = match[1];
        const hasAttentionSoftBg = /background(?:-color)?\s*:\s*var\(--status-attention-soft\)/.test(block);
        const hasAttentionColor = /(?:^|[;\s])color\s*:\s*var\(--status-attention\)/.test(block);
        expect(hasAttentionSoftBg && hasAttentionColor, `${path}: ${block.trim()}`).toBe(false);
      }
    }
    const issuesCss = Object.entries(rawStyles).find(([p]) => p.endsWith("issues.css"))?.[1] ?? "";
    expect(issuesCss).toMatch(/\.issue-comment\s+a\s*,\s*\.issue-comment\s+\.external-link\s*\{[^}]*color\s*:\s*var\(--text-primary\)/);
    const dialogCss = Object.entries(rawStyles).find(([p]) => p.endsWith("dialog.css"))?.[1] ?? "";
    expect(dialogCss).toMatch(/\.ui-alert-btn-confirm:hover:not\(:disabled\)\s*\{[^}]*background\s*:\s*var\(--accent-soft\)[^}]*color\s*:\s*var\(--text-primary\)/);
  });
});
