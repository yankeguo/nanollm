import "../test/dom";
import { afterEach, beforeEach, describe, expect, mock, test } from "bun:test";
import { hydrate, render } from "preact";
import { act } from "preact/test-utils";
import { CallsPage } from "../pages/CallsPage";
import { callsPage, jsonResponse } from "../test/fixtures";

function tick() {
  return new Promise((resolve) => setTimeout(resolve, 0));
}

describe("Calls filters", () => {
  let container: HTMLDivElement;
  let reload: ReturnType<typeof mock>;
  let reloadDescriptor: PropertyDescriptor | undefined;

  beforeEach(() => {
    container = document.createElement("div");
    document.body.appendChild(container);
    window.history.replaceState({}, "", "/calls");
    reloadDescriptor = Object.getOwnPropertyDescriptor(window.location, "reload");
    reload = mock(() => undefined);
    Object.defineProperty(window.location, "reload", { configurable: true, value: reload });
  });

  afterEach(async () => {
    await act(async () => render(null, container));
    container.remove();
    if (reloadDescriptor) Object.defineProperty(window.location, "reload", reloadDescriptor);
    mock.restore();
  });

  test("hydrates the empty Go mount point into the complete page", async () => {
    container.innerHTML = "";
    const fetchMock = mock(async (_input: RequestInfo | URL) => jsonResponse(callsPage()));
    await act(async () => {
      hydrate(<CallsPage initial={callsPage()} fetchImpl={fetchMock as unknown as typeof fetch} />, container);
    });
    expect(container.querySelector("header")).not.toBeNull();
    expect(container.querySelector("select[aria-label='Model filter']")).not.toBeNull();
    const heading = container.querySelector("h1")!.parentElement!.parentElement!;
    expect(heading.querySelector("[role='radiogroup'][aria-label='Time range']")).not.toBeNull();
    expect(container.querySelector("section[aria-label='Dashboard filters'] [role='radiogroup']")).toBeNull();
    expect(container.querySelector("select[name='range']")).toBeNull();
    const inputValue = container.querySelector("[data-testid='input-token-value']");
    expect(inputValue?.classList.contains("inline-flex")).toBe(true);
    expect(inputValue?.parentElement?.classList.contains("flex")).toBe(true);
    expect(inputValue?.parentElement?.classList.contains("justify-end")).toBe(true);
    expect(fetchMock).toHaveBeenCalledTimes(0);
  });

  test("dimension changes fetch JSON and pushState without a full page reload", async () => {
    const initial = callsPage();
    const updated = callsPage();
    updated.filter = { ...updated.filter!, model: "fast" };
    const fetchMock = mock(async (_input: RequestInfo | URL, _init?: RequestInit) => jsonResponse(updated));
    await act(async () => {
      render(<CallsPage initial={initial} fetchImpl={fetchMock as unknown as typeof fetch} />, container);
      await tick();
    });
    const baselineWindow = container.querySelector(".window-filter")!.outerHTML;
    const select = container.querySelector<HTMLSelectElement>("select[aria-label='Model filter']");
    expect(select).not.toBeNull();
    await act(async () => {
      select!.value = "fast";
      select!.dispatchEvent(new Event("change", { bubbles: true }));
      await tick();
      await tick();
    });

    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock.mock.calls[0]?.[0]).toBe("/calls?model=fast");
    expect(window.location.pathname + window.location.search).toBe("/calls?model=fast");
    expect(reload).toHaveBeenCalledTimes(0);
    expect(container.querySelector("select[aria-label='Model filter']")?.getAttribute("class")).toContain("input-active");
    expect(container.querySelector(".filter-chip")?.textContent).toBe("1 active");
    expect(container.querySelector(".window-filter")!.outerHTML).toBe(baselineWindow);
    expect(container.querySelector(".window-filter")!.querySelector(".filter-chip")).toBeNull();
    expect(container.querySelector("section[aria-label='Dashboard filters']")!.querySelector("[data-testid='filter-status']")).not.toBeNull();
  });

  test("popstate restores the previous query through fetch instead of reload", async () => {
    const initial = callsPage();
    const updated = callsPage();
    updated.filter = { ...updated.filter!, model: "fast" };
    let requests = 0;
    const fetchMock = mock(async (_input: RequestInfo | URL) => {
      requests++;
      return jsonResponse(requests === 1 ? updated : initial);
    });
    await act(async () => {
      render(<CallsPage initial={initial} fetchImpl={fetchMock as unknown as typeof fetch} />, container);
    });
    const select = container.querySelector<HTMLSelectElement>("select[aria-label='Model filter']")!;
    await act(async () => {
      select.value = "fast";
      select.dispatchEvent(new Event("change", { bubbles: true }));
      await tick();
      await tick();
    });
    expect(window.location.search).toBe("?model=fast");
    await act(async () => {
      window.history.pushState({}, "", "/calls");
      window.dispatchEvent(new Event("popstate"));
      await tick();
      await tick();
    });
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(fetchMock.mock.calls[1]?.[0]).toBe("/calls");
    expect(container.querySelector<HTMLSelectElement>("select[aria-label='Model filter']")?.value).toBe("");
    expect(reload).toHaveBeenCalledTimes(0);
  });

  test("numbered pagers are centered above and below with ellipses and accessible current pages", async () => {
    const initial = callsPage();
    initial.calls = {
      ...initial.calls!,
      total: 1000, total_pages: 20, page: 6,
      prev: "/calls?model=fast&page=5&range=30d", next: "/calls?model=fast&page=7&range=30d",
      base_url: "/calls?model=fast&range=30d",
    };
    const fetchMock = mock(async (_input: RequestInfo | URL) => jsonResponse(callsPage()));
    const pushStateDescriptor = Object.getOwnPropertyDescriptor(window.history, "pushState");
    const pushState = mock(window.history.pushState.bind(window.history));
    Object.defineProperty(window.history, "pushState", { configurable: true, writable: true, value: pushState });
    try {
      await act(async () => {
        render(<CallsPage initial={initial} fetchImpl={fetchMock as unknown as typeof fetch} />, container);
        await tick();
      });

      expect(fetchMock).toHaveBeenCalledTimes(0);
      expect(pushState).toHaveBeenCalledTimes(0);
      expect(container.querySelector("h2")?.textContent).toContain("Calls");
      expect(container.querySelector("h2")?.textContent).toContain("1 on this page");
      const filterTotal = container.querySelector("[data-testid='filter-window-total']");
      expect(filterTotal?.textContent).toBe(" · 1,000 calls in this filter window");
      expect(filterTotal?.parentElement?.textContent).toContain("Use j / k to move");
      expect(filterTotal?.parentElement?.classList.contains("text-fg-subtle")).toBe(true);
      expect(container.querySelector("section[aria-label='Call records'] .notice-info")).toBeNull();
      expect(container.textContent).not.toContain("Numbered jumps are bounded");
      expect(container.querySelectorAll("nav[aria-label='Calls pages'] a[aria-current='page']")).toHaveLength(2);
      const pagers = container.querySelectorAll("nav[aria-label='Calls pages']");
      expect(pagers).toHaveLength(2);
      pagers.forEach((pager) => {
        expect(pager.parentElement?.classList.contains("justify-center")).toBe(true);
        expect(pager.querySelector("a[aria-label='First page']")).not.toBeNull();
        expect(pager.querySelector("a[aria-label='Last page']")).not.toBeNull();
        expect(pager.querySelector("a[aria-current='page']")?.textContent).toBe("6");
        pager.querySelectorAll("a[aria-label^='Page ']").forEach((link) => {
          expect(link.querySelector("span")?.classList.contains("min-w-5")).toBe(true);
          expect(link.querySelector("span")?.classList.contains("text-center")).toBe(true);
        });
        expect(pager.textContent).toContain("4");
        expect(pager.textContent).toContain("8");
        expect(pager.textContent).toContain("…");
        expect(pager.querySelector("[aria-label='Page 6 of 20']")).not.toBeNull();
      });
      await act(async () => {
        container.querySelector("a[aria-label='Page 7']")!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }));
        await tick();
        await tick();
      });
      expect(fetchMock.mock.calls[0]?.[0]).toBe("/calls?model=fast&range=30d&page=7");
      expect(window.location.search).toBe("?model=fast&range=30d&page=7");
      expect(reload).toHaveBeenCalledTimes(0);
    } finally {
      if (pushStateDescriptor) Object.defineProperty(window.history, "pushState", pushStateDescriptor);
    }
  });

  test("keeps pagers around the table in DOM order without a fixed-height scroller", async () => {
    const initial = callsPage();
    initial.calls!.next = `/calls?before=${initial.calls!.rows[0]!.id}`;
    await act(async () => {
      render(<CallsPage initial={initial} />, container);
    });

    const pagers = container.querySelectorAll("nav[aria-label='Calls pages']");
    const tableScroll = container.querySelector<HTMLDivElement>(".tbl-scroll")!;
    expect(pagers).toHaveLength(2);
    expect(tableScroll).not.toBeNull();
    expect(pagers[0]!.compareDocumentPosition(tableScroll)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    expect(tableScroll.compareDocumentPosition(pagers[1]!)).toBe(Node.DOCUMENT_POSITION_FOLLOWING);
    expect(tableScroll.classList.contains("max-h-[72vh]")).toBe(false);
  });

  test("omits the filter total and developer notice in cursor mode or when the total is invalid", async () => {
    const initial = callsPage();
    for (const calls of [
      { page: 0, total: 0 },
      { page: 1, total: Number.NaN },
      { page: 1, total: Number.POSITIVE_INFINITY },
      { page: 1, total: -1 },
    ]) {
      initial.calls = { ...initial.calls!, ...calls };
      await act(async () => render(<CallsPage initial={initial} />, container));
      expect(container.querySelector("[data-testid='filter-window-total']")).toBeNull();
      expect(container.querySelector("section[aria-label='Call records'] .notice-info")).toBeNull();
      expect(container.textContent).not.toContain("Deep history uses efficient");
    }
  });

  test("cursor links preserve filters and popstate restores the prior cursor", async () => {
    const initial = callsPage();
    initial.calls = { ...initial.calls!, page: 0, total: 0, total_pages: 0, page_size: 0, max_offset: 0 };
    initial.filter = { ...initial.filter!, model: "fast" };
    const before = initial.calls!.rows[0]!.id;
    initial.calls!.next = `/calls?before=${before}&model=fast`;
    initial.calls!.rows[0]!.detail_url += `?before=${before}&model=fast`;
    const updated = callsPage();
    updated.filter = { ...updated.filter!, model: "fast" };
    updated.calls!.prev = `/calls?after=${before}&model=fast`;
    let requests = 0;
    const fetchMock = mock(async (_input: RequestInfo | URL, _init?: RequestInit) => {
      requests++;
      return jsonResponse(requests === 1 ? updated : initial);
    });
    await act(async () => {
      render(<CallsPage initial={initial} fetchImpl={fetchMock as unknown as typeof fetch} />, container);
      await tick();
    });
    const next = container.querySelector<HTMLAnchorElement>("a[aria-label='Next page']");
    expect(next).not.toBeNull();
    await act(async () => {
      next!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }));
      await tick();
      await tick();
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(fetchMock.mock.calls[0]?.[0]).toBe(`/calls?before=${before}&model=fast`);
    expect(window.location.search).toBe(`?before=${before}&model=fast`);
    expect(reload).toHaveBeenCalledTimes(0);

    await act(async () => {
      window.history.pushState({}, "", "/calls?model=fast");
      window.dispatchEvent(new Event("popstate"));
      await tick();
      await tick();
    });
    expect(fetchMock).toHaveBeenCalledTimes(2);
    expect(fetchMock.mock.calls[1]?.[0]).toBe("/calls?model=fast");
    expect(reload).toHaveBeenCalledTimes(0);
  });
});
