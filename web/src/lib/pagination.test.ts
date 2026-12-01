import { describe, expect, test } from "bun:test";
import { callsPage } from "../test/fixtures";
import { numberedPageAccessible, numberedPageURL, paginationItems } from "./pagination";

describe("numbered calls pagination", () => {
  test("keeps first/last and a two-page neighbourhood with one ellipsis per gap", () => {
    expect(paginationItems(1, 1)).toEqual([1]);
    expect(paginationItems(1, 7)).toEqual([1, 2, 3, "ellipsis", 7]);
    expect(paginationItems(1, 20)).toEqual([1, 2, 3, "ellipsis", 20]);
    expect(paginationItems(6, 20)).toEqual([1, "ellipsis", 4, 5, 6, 7, 8, "ellipsis", 20]);
    expect(paginationItems(10, 20)).toEqual([1, "ellipsis", 8, 9, 10, 11, 12, "ellipsis", 20]);
    expect(paginationItems(19, 20)).toEqual([1, "ellipsis", 17, 18, 19, 20]);
    expect(paginationItems(0, 20)).toEqual([]);
    expect(paginationItems(21, 20)).toEqual([]);
  });

  test("page URLs replace navigation state and preserve every filter parameter", () => {
    const page = callsPage();
    page.calls!.base_url = "/calls?range=custom&from=2026-08-01T00%3A00%3A00Z&to=2026-08-08T00%3A00%3A00Z&tz=Asia%2FShanghai&model=fast&provider=primary&api_key=alice&outcome=ok";
    page.calls!.total = 1000;
    page.calls!.total_pages = 20;
    const url = numberedPageURL(page.calls!, 6);
    const parsed = new URL(url, "http://nanollm.invalid");
    expect(parsed.searchParams.get("page")).toBe("6");
    for (const [key, value] of [
      ["range", "custom"], ["from", "2026-08-01T00:00:00Z"], ["to", "2026-08-08T00:00:00Z"],
      ["tz", "Asia/Shanghai"], ["model", "fast"], ["provider", "primary"], ["api_key", "alice"], ["outcome", "ok"],
    ]) expect(parsed.searchParams.get(key)).toBe(value);
    // Negative control: dropping this merge would lose all of the assertions above.
    expect(url).not.toBe("/calls?page=6");
  });

  test("deep middle jumps are disabled while first and last stay accessible", () => {
    const page = callsPage();
    page.calls!.total = 1_000_000;
    page.calls!.total_pages = 20_000;
    expect(numberedPageAccessible(page.calls!, 1)).toBe(true);
    expect(numberedPageAccessible(page.calls!, 200)).toBe(true);
    expect(numberedPageAccessible(page.calls!, 201)).toBe(false);
    expect(numberedPageAccessible(page.calls!, 10_000)).toBe(false);
    expect(numberedPageAccessible(page.calls!, 20_000)).toBe(true);
    expect(numberedPageURL(page.calls!, 201)).toBe("");
    expect(numberedPageURL(page.calls!, 20_000)).toBe("/calls?page=20000");
  });
});
