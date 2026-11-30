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

  test("disabled and current pager links never navigate, even with modified clicks", async () => {
    const initial = callsPage();
    initial.calls!.total_pages = 2;
    initial.calls!.next = "/calls?page=2";
    initial.calls!.pages = [
      { num: 1, url: "/calls", active: true, gap: false },
      { num: 2, url: "/calls?page=2", active: false, gap: false },
    ];
    const fetchMock = mock(async () => jsonResponse(callsPage()));
    const pushStateDescriptor = Object.getOwnPropertyDescriptor(window.history, "pushState");
    const pushState = mock(window.history.pushState.bind(window.history));
    Object.defineProperty(window.history, "pushState", { configurable: true, writable: true, value: pushState });
    try {
      await act(async () => {
        render(<CallsPage initial={initial} fetchImpl={fetchMock as unknown as typeof fetch} />, container);
        await tick();
      });

      const newer = container.querySelector<HTMLAnchorElement>("a[aria-label='Newer']")!;
      expect(newer.getAttribute("aria-disabled")).toBe("true");
      const disabledClick = new MouseEvent("click", { bubbles: true, cancelable: true, button: 0, ctrlKey: true });
      newer.dispatchEvent(disabledClick);
      expect(disabledClick.defaultPrevented).toBe(true);

      const current = container.querySelector<HTMLAnchorElement>("a[aria-current='page']")!;
      expect(current.getAttribute("aria-disabled")).toBe("true");
      const currentClick = new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 });
      await act(async () => {
        current.dispatchEvent(currentClick);
        await tick();
        await tick();
      });
      expect(currentClick.defaultPrevented).toBe(true);
      expect(fetchMock).toHaveBeenCalledTimes(0);
      expect(pushState).toHaveBeenCalledTimes(0);
    } finally {
      if (pushStateDescriptor) Object.defineProperty(window.history, "pushState", pushStateDescriptor);
    }
  });

  test("pager links also update through the client router", async () => {
    const initial = callsPage();
    initial.calls!.total_pages = 2;
    initial.calls!.next = "/calls?page=2";
    initial.calls!.pages = [
      { num: 1, url: "/calls", active: true, gap: false },
      { num: 2, url: "/calls?page=2", active: false, gap: false },
    ];
    const updated = callsPage();
    updated.calls!.page = 2;
    const fetchMock = mock(async (_input: RequestInfo | URL, _init?: RequestInit) => jsonResponse(updated));
    await act(async () => {
      render(<CallsPage initial={initial} fetchImpl={fetchMock as unknown as typeof fetch} />, container);
      await tick();
    });
    const older = container.querySelector<HTMLAnchorElement>("a[aria-label='Older']");
    expect(older).not.toBeNull();
    await act(async () => {
      older!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }));
      await tick();
      await tick();
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(window.location.search).toBe("?page=2");
    expect(reload).toHaveBeenCalledTimes(0);
  });
});
