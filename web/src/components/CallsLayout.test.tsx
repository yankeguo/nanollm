import { describe, expect, test } from "bun:test";

const source = await Bun.file(new URL("../entries/main.css", import.meta.url)).text();

function appliedUtilities(selector: string): string[] {
  const escaped = selector.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const rule = source.match(new RegExp(`${escaped}\\s*\\{([^}]*)\\}`))?.[1];
  expect(rule, `missing CSS rule for ${selector}`).toBeDefined();
  return rule!.match(/@apply\s+([^;]+);/)?.[1]?.trim().split(/\s+/) ?? [];
}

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
