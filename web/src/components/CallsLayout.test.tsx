import { describe, expect, test } from "bun:test";

const source = await Bun.file(new URL("../entries/main.css", import.meta.url)).text();

function appliedUtilities(selector: string): string[] {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const rule = source.match(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`))?.[1];
  expect(rule, `missing CSS rule for ${selector}`).toBeDefined();
  return rule!.match(/@apply\s+([^;]+);/)?.[1]?.trim().split(/\s+/) ?? [];
}

function themeVariables(dark: boolean): Record<string, string> {
  const root = source.match(/:root\s*\{([^}]*)\}/)?.[1] ?? "";
  const darkRoot = source.match(/@media \(prefers-color-scheme: dark\)\s*\{\s*:root\s*\{([^}]*)\}/)?.[1] ?? "";
  const variables: Record<string, string> = {};
  for (const match of `${root}\n${dark ? darkRoot : ""}`.matchAll(/(--[\w-]+):\s*(#[0-9a-f]{6})/gi)) variables[match[1]!] = match[2]!;
  return variables;
}

function contrast(foreground: string, background: string): number {
  const luminance = (color: string) => {
    const channels = [1, 3, 5].map((offset) => Number.parseInt(color.slice(offset, offset + 2), 16) / 255).map((value) => value <= 0.04045 ? value / 12.92 : ((value + 0.055) / 1.055) ** 2.4);
    return channels[0]! * 0.2126 + channels[1]! * 0.7152 + channels[2]! * 0.0722;
  };
  const values = [luminance(foreground), luminance(background)].sort((a, b) => b - a);
  return (values[0]! + 0.05) / (values[1]! + 0.05);
}

describe("Token bar CSS contract", () => {
  test("compact and full tracks share semantic tokens and preserve segment gaps", () => {
    for (const selector of [".inbar", ".tokenbar"]) {
      const utilities = appliedUtilities(selector);
      expect(utilities).toContain("bg-token-track");
      expect(utilities).toContain("gap-px");
    }
    expect(appliedUtilities(".inbar")).toContain("w-24");
    expect(appliedUtilities(".inbar")).toContain("h-2.5");
    for (const [segment, token] of [["cache", "bg-token-cache"], ["uncached", "bg-token-uncached"], ["output", "bg-token-output"]]) {
      for (const selector of [`.inbar-${segment}`, `.tokenbar-${segment}`]) {
        if (segment === "output" && selector.startsWith(".inbar")) continue;
        expect(appliedUtilities(selector)).toContain(token!);
      }
    }
  });

  test("adjacent segments and segment/track boundaries meet non-text contrast thresholds in both themes", () => {
    for (const dark of [false, true]) {
      const theme = themeVariables(dark);
      const mode = dark ? "dark" : "light";
      const cache = theme["--token-cache"]!;
      const uncached = theme["--token-uncached"]!;
      const output = theme["--token-output"]!;
      const track = theme["--token-track"]!;
      expect(contrast(cache, uncached), `${mode} cached against uncached`).toBeGreaterThanOrEqual(3);
      expect(contrast(uncached, output), `${mode} uncached against output`).toBeGreaterThanOrEqual(3);
      for (const segment of [cache, uncached, output]) {
        expect(contrast(segment, track), `${mode} segment ${segment} against ${track}`).toBeGreaterThanOrEqual(3);
        expect(contrast(segment, theme["--surface"]!), `${mode} segment ${segment} against surface`).toBeGreaterThanOrEqual(3);
      }
    }
  });
});

describe("Calls table layout CSS contract", () => {
  test("scrolls only horizontally without a fixed height or nested vertical scroller", () => {
    const utilities = appliedUtilities(".tbl-scroll");
    expect(source.match(/\.tbl-scroll\s*\{([^}]*)\}/)?.[1]).not.toContain("max-h-");
    expect(utilities).toContain("overflow-x-auto");
    expect(utilities).not.toContain("overflow-auto");
  });

  test("contains narrow table overflow without clipping its own horizontal scroller", () => {
    const narrow = source.match(/@media \(max-width: 81\.999rem\)\s*\{([\s\S]*?)\n  \}/)?.[1];
    expect(narrow).toContain("contain: layout");
    const utilities = appliedUtilities(".tbl-scroll");
    expect(utilities).toContain("overflow-x-auto");
    expect(utilities).toContain("overflow-y-hidden");
  });

  test("uses viewport sticky headers on wide screens and horizontal scrolling on narrow screens", () => {
    const utilities = appliedUtilities(".tbl thead th");
    expect(utilities).toContain("sticky");
    expect(utilities).toContain("top-[63px]");
    const wide = source.match(/@media \(min-width: 82rem\)\s*\{([\s\S]*?)\n  \}/)?.[1];
    expect(wide).toContain("overflow-x-clip");
    const narrow = source.match(/@media \(max-width: 81\.999rem\)\s*\{([\s\S]*?)\n  \}/)?.[1];
    expect(narrow).toContain("position: static");
  });
});
