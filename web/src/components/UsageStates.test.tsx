import "../test/dom";
import { afterEach, beforeEach, describe, expect, mock, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import { UsagePage } from "../pages/UsagePage";
import { jsonResponse, pageData, testFilter } from "../test/fixtures";
import type { PageData } from "../types";

const tick = () => new Promise((resolve) => setTimeout(resolve, 0));

function usage(calls = 1): PageData {
  return {
    ...pageData("usage"),
    filter: { ...testFilter, action: "/usage", range: "7d" },
    totals: { calls, input: 100, output: 40, cache: 25, uncached: 75, first_token: 123 },
  };
}

describe("Usage states", () => {
  let container: HTMLDivElement;
  beforeEach(() => {
    container = document.createElement("div");
    document.body.appendChild(container);
    window.history.replaceState({}, "", "/usage");
  });
  afterEach(async () => {
    await act(async () => render(null, container));
    container.remove();
    mock.restore();
  });

  test("six KPI cards include cache splits and aggregate TTFT", async () => {
    await act(async () => render(<UsagePage initial={usage()} />, container));
    expect(container.querySelectorAll("[data-testid='usage-kpis'] > section.card")).toHaveLength(6);
    expect(container.textContent).toContain("123ms");
    expect(container.textContent).toContain("25% of input");
    expect(container.textContent).toContain("Uncached");
  });

  test("zero calls render a friendly empty state rather than blank charts", async () => {
    await act(async () => render(<UsagePage initial={usage(0)} />, container));
    expect(container.querySelector("[data-testid='empty-state']")?.textContent).toContain("No usage in this window");
    expect(container.textContent).toContain("wider time range");
  });

  test("filter navigation shows KPI and chart skeletons", async () => {
    let release!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => { release = resolve; });
    await act(async () => render(<UsagePage initial={usage()} fetchImpl={mock(async () => pending) as unknown as typeof fetch} />, container));
    const select = container.querySelector<HTMLSelectElement>("select[aria-label='Model filter']")!;
    await act(async () => {
      select.value = "fast";
      select.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(container.querySelector("[data-testid='loading-skeleton']")).not.toBeNull();
    expect(container.querySelectorAll(".skeleton").length).toBeGreaterThan(10);
    await act(async () => {
      release(jsonResponse(usage()));
      await tick();
      await tick();
    });
    expect(container.querySelector("[data-testid='loading-skeleton']")).toBeNull();
  });

  test("failed refresh retains KPI data and announces the error", async () => {
    const fetchMock = mock(async () => jsonResponse({}, 502));
    await act(async () => render(<UsagePage initial={usage()} fetchImpl={fetchMock as unknown as typeof fetch} />, container));
    const select = container.querySelector<HTMLSelectElement>("select[aria-label='Model filter']")!;
    await act(async () => {
      select.value = "fast";
      select.dispatchEvent(new Event("change", { bubbles: true }));
      await tick();
      await tick();
    });
    expect(container.querySelector("[role='alert']")?.textContent).toContain("HTTP 502");
    expect(container.querySelectorAll("[data-testid='usage-kpis'] > section.card")).toHaveLength(6);
  });
});
