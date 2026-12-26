import { describe, expect, it } from "vitest";

const rawStyles = import.meta.glob("../styles/[a-z0-9]*.css", { query: "?raw", import: "default", eager: true }) as Record<string, string>;
const styles: Record<string, string> = Object.fromEntries(
  Object.entries(rawStyles).map(([path, text]) => [path.split("/").pop() ?? path, text]),
);
const tokensCss = styles["tokens.css"] ?? "";
const fontsCss = styles["fonts.css"] ?? "";

function extractBlock(css: string, selector: string): string {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const match = css.match(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`));
  return match ? match[1] : "";
}

function parseCustomProps(block: string): Map<string, string> {
  const props = new Map<string, string>();
  for (const match of block.matchAll(/(--[a-z0-9-]+)\s*:\s*([^;]+);/g)) {
    props.set(match[1], match[2].trim());
  }
  return props;
}

function splitLightDarkArgs(args: string): [string, string] | null {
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

function resolveLightDark(value: string, mode: "light" | "dark"): string {
  let result = "";
  let cursor = 0;
  while (cursor < value.length) {
    const start = value.indexOf("light-dark(", cursor);
    if (start === -1) {
      result += value.slice(cursor);
      break;
    }
    result += value.slice(cursor, start);
    let depth = 1;
    let end = start + "light-dark(".length;
    while (end < value.length && depth > 0) {
      if (value[end] === "(") {
        depth += 1;
      } else if (value[end] === ")") {
        depth -= 1;
      }
      end += 1;
    }
    const inner = value.slice(start + "light-dark(".length, end - 1);
    const pair = splitLightDarkArgs(inner);
    expect(pair, `invalid light-dark(${inner})`).not.toBeNull();
    if (pair) {
      result += mode === "light" ? pair[0] : pair[1];
    }
    cursor = end;
  }
  return result;
}

describe("design tokens", () => {
  it("defines dark values once via light-dark() and switches only color-scheme per data-theme", () => {
    expect(tokensCss).not.toMatch(/@media\s*\(\s*prefers-color-scheme\s*:\s*dark\s*\)/);

    const rootBlock = extractBlock(tokensCss, ":root");
    const lightBlock = extractBlock(tokensCss, 'html[data-theme="light"]');
    const darkBlock = extractBlock(tokensCss, 'html[data-theme="dark"]');
    const autoBlock = extractBlock(tokensCss, 'html[data-theme="auto"]');

    expect(rootBlock).toMatch(/color-scheme:\s*light dark;/);
    expect(lightBlock).toMatch(/color-scheme:\s*light;/);
    expect(darkBlock).toMatch(/color-scheme:\s*dark;/);
    expect(autoBlock).toMatch(/color-scheme:\s*light dark;/);

    expect(parseCustomProps(lightBlock).size).toBe(0);
    expect(parseCustomProps(darkBlock).size).toBe(0);
    expect(parseCustomProps(autoBlock).size).toBe(0);
  });

  it("keeps identical key sets for light and dark themes and matches UIv2 core values", () => {
    const props = parseCustomProps(extractBlock(tokensCss, ":root"));
    const light = new Map<string, string>();
    const dark = new Map<string, string>();

    for (const [key, raw] of props.entries()) {
      if (raw.includes("light-dark(")) {
        const l = resolveLightDark(raw, "light");
        const d = resolveLightDark(raw, "dark");
        expect(l, `${key} light`).not.toBe("");
        expect(d, `${key} dark`).not.toBe("");
        light.set(key, l);
        dark.set(key, d);
      }
    }

    expect([...light.keys()].sort()).toEqual([...dark.keys()].sort());
    expect(light.size).toBeGreaterThanOrEqual(40);

    expect(light.get("--bg-page")).toBe("#f2f2f4");
    expect(dark.get("--bg-page")).toBe("#141518");
    expect(light.get("--accent")).toBe("#467e29");
    expect(dark.get("--accent")).toBe("#7db562");
    expect(light.get("--text-primary")).toBe("#17181a");
    expect(dark.get("--text-primary")).toBe("#e4e5e8");
    expect(light.get("--bg-scrim")).toBe("rgba(0, 0, 0, 0.28)");
    expect(dark.get("--bg-scrim")).toBe("rgba(0, 0, 0, 0.5)");
    expect(light.get("--elevation-2")).toBe("0 8px 28px rgba(0, 0, 0, 0.12), 0 0 0 1px rgba(0, 0, 0, 0.05)");
    expect(dark.get("--elevation-2")).toBe("0 8px 28px rgba(0, 0, 0, 0.4), 0 0 0 1px rgba(255, 255, 255, 0.08)");

    expect(props.get("--radius-card")).toBe("11px");
    expect(props.get("--radius-group")).toBe("20px");
    expect(props.get("--radius-panel")).toBe("16px");
    expect(props.get("--radius-sheet")).toBe("28px");
    expect(props.get("--radius-tile")).toBe("12px");
    expect(props.get("--radius-badge")).toBe("6px");
    expect(props.get("--radius-pill")).toBe("999px");
    expect(props.get("--size-control")).toBe("44px");
    expect(props.get("--size-board-column-empty")).toBeUndefined();
    expect(props.get("--size-board-column-min")).toBe("260px");
    expect(props.get("--size-split-medium-min")).toBe("780px");
    expect(props.get("--size-split-wide-min")).toBe("1044px");
    expect(props.get("--size-split-detail-collapse")).toBe("1424px");
    expect(props.get("--duration-spinner-rotation")).toBe("0.8s");
  });

  it("forbids raw color literals outside tokens.css and legacy system-font variables", () => {
    for (const [name, text] of Object.entries(styles)) {
      expect(text, name).not.toMatch(/--system-font-(?:sans|mono)/);
      if (name === "tokens.css") {
        continue;
      }
      expect(text, `${name} hex color`).not.toMatch(/#[0-9a-fA-F]{3,8}\b/);
      expect(text, `${name} rgb/hsl color`).not.toMatch(/\b(?:rgba?|hsla?)\s*\(/i);
    }
  });

  it("bundles Inter and JetBrains Mono locally with no external URLs", () => {
    expect(fontsCss).toContain('font-family: "Inter"');
    expect(fontsCss).toContain('font-family: "JetBrains Mono"');
    expect(fontsCss).toContain("inter-latin.woff2");
    expect(fontsCss).toContain("jetbrains-mono-latin.woff2");
    expect(fontsCss).toContain("font-display: swap");
    expect(fontsCss).not.toMatch(/https?:\/\//i);
  });
});
