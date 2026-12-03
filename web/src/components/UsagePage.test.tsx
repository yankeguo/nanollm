import "../test/dom";
import { afterEach, beforeEach, describe, expect, mock, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import type { PageData } from "../types";
import { UsagePage } from "../pages/UsagePage";
import { jsonResponse, pageData, testFilter } from "../test/fixtures";

const tick = () => new Promise((resolve) => setTimeout(resolve, 0));

function usagePage(range = "7d"): PageData {
  return {
    ...pageData("usage"),
    filter: {
      ...testFilter,
      action: "/usage",
      range,
      range_options: ["24h", "7d", "30d", "90d", "custom"],
      tz: "Asia/Shanghai",
      tz_explicit: true,
      from_local: range === "custom" ? "2026-01-01T08:00" : "",
      to_local: range === "custom" ? "2026-01-02T08:00" : "",
      from_rfc: range === "custom" ? "2026-01-01T00:00:00Z" : "",
      to_rfc: range === "custom" ? "2026-01-02T00:00:00Z" : "",
    },
    totals: { calls: 1, input: 10, output: 5, cache: 2, uncached: 8, first_token: 20 },
  };
}

describe("Usage client navigation", () => {
  let container: HTMLDivElement;
  let pushState: ReturnType<typeof mock>;
  let pushStateDescriptor: PropertyDescriptor | undefined;

  beforeEach(() => {
    container = document.createElement("div");
    document.body.appendChild(container);
    window.history.replaceState({}, "", "/usage");
    pushStateDescriptor = Object.getOwnPropertyDescriptor(window.history, "pushState");
    pushState = mock(window.history.pushState.bind(window.history));
    Object.defineProperty(window.history, "pushState", { configurable: true, writable: true, value: pushState });
  });

  afterEach(async () => {
    await act(async () => render(null, container));
    container.remove();
    if (pushStateDescriptor) Object.defineProperty(window.history, "pushState", pushStateDescriptor);
    mock.restore();
  });

  test("custom range submit prevents native navigation and pushes the JSON route into real history", async () => {
    const initial = usagePage("custom");
    const fetchMock = mock(async (_input: RequestInfo | URL, _init?: RequestInit) => jsonResponse(initial));
    await act(async () => {
      render(<UsagePage initial={initial} fetchImpl={fetchMock as unknown as typeof fetch} />, container);
      await tick();
    });

    const submit = new Event("submit", { bubbles: true, cancelable: true });
    await act(async () => {
      container.querySelector("form.rangefilter")!.dispatchEvent(submit);
      await tick();
      await tick();
    });

    expect(submit.defaultPrevented).toBe(true);
    expect(pushState).toHaveBeenCalledTimes(1);
    const [state, unused, url] = pushState.mock.calls[0]!;
    expect(state).toEqual({ nanollm: true });
    expect(unused).toBe("");
    expect(typeof url).toBe("string");
    const target = new URL(url as string, window.location.origin);
    expect(target.pathname).toBe("/usage");
    expect(target.searchParams.get("range")).toBe("custom");
    expect(target.searchParams.get("tz")).toBe("Asia/Shanghai");
    expect(target.searchParams.get("from")).toBe("2026-01-01T00:00:00.000Z");
    expect(target.searchParams.get("to")).toBe("2026-01-02T00:00:00.000Z");
    expect(window.location.pathname + window.location.search).toBe(url);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock.mock.calls[0]?.[0]).toBe(url);
    expect(fetchMock.mock.calls[0]?.[1]?.headers).toEqual({ Accept: "application/json" });
  });

  test("dimension changes retain the preset timezone in the pushed URL", async () => {
    const initial = usagePage();
    const updated = usagePage();
    updated.filter = { ...updated.filter!, model: "fast" };
    const fetchMock = mock(async (_input: RequestInfo | URL) => jsonResponse(updated));
    await act(async () => {
      render(<UsagePage initial={initial} fetchImpl={fetchMock as unknown as typeof fetch} />, container);
      await tick();
    });

    const baselineWindow = container.querySelector(".window-filter")!.outerHTML;
    const select = container.querySelector<HTMLSelectElement>("select[aria-label='Model filter']")!;
    await act(async () => {
      select.value = "fast";
      select.dispatchEvent(new Event("change", { bubbles: true, cancelable: true }));
      await tick();
      await tick();
    });

    expect(pushState).toHaveBeenCalledTimes(1);
    const url = pushState.mock.calls[0]?.[2];
    expect(url).toBe("/usage?tz=Asia%2FShanghai&model=fast");
    expect(window.location.pathname + window.location.search).toBe(url);
    expect(fetchMock.mock.calls[0]?.[0]).toBe(url);
    expect(container.querySelector<HTMLSelectElement>("select[aria-label='Model filter']")?.value).toBe("fast");
    expect(container.querySelector(".filter-chip")?.textContent).toBe("1 active");
    expect(container.querySelector(".window-filter")!.outerHTML).toBe(baselineWindow);
    expect(container.querySelector(".window-filter")!.querySelector(".filter-chip")).toBeNull();
    expect(container.querySelector("section[aria-label='Dashboard filters']")!.querySelector("[data-testid='filter-status']")).not.toBeNull();
  });

  test("dimension changes keep open Custom range inputs and select focus intact", async () => {
    const initial = usagePage();
    const updated = usagePage();
    updated.filter = { ...updated.filter!, model: "fast" };
    const fetchMock = mock(async () => jsonResponse(updated));
    await act(async () => {
      render(<UsagePage initial={initial} fetchImpl={fetchMock as unknown as typeof fetch} />, container);
      await tick();
    });

    const custom = Array.from(container.querySelectorAll<HTMLButtonElement>("[role='radio']")).find((r) => r.textContent === "Custom")!;
    await act(async () => custom.click());
    expect(container.querySelector("form.rangefilter")).not.toBeNull();

    const select = container.querySelector<HTMLSelectElement>("select[aria-label='Model filter']")!;
    select.focus();
    await act(async () => {
      select.value = "fast";
      select.dispatchEvent(new Event("change", { bubbles: true, cancelable: true }));
      await tick();
      await tick();
    });
    expect(document.activeElement).toBe(select);
    expect(container.querySelector("form.rangefilter")).not.toBeNull();
  });
});
