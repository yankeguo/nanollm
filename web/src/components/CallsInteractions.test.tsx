import "../test/dom";
import { afterEach, beforeEach, describe, expect, mock, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import { CallsPage } from "../pages/CallsPage";
import { callsPage, jsonResponse, testCall } from "../test/fixtures";

const tick = () => new Promise((resolve) => setTimeout(resolve, 0));

describe("Calls states and keyboard interactions", () => {
  let container: HTMLDivElement;

  beforeEach(() => {
    container = document.createElement("div");
    document.body.appendChild(container);
    window.history.replaceState({}, "", "/calls");
  });

  afterEach(async () => {
    await act(async () => render(null, container));
    container.remove();
    mock.restore();
  });

  test("empty rows render guidance and shared structural classes", async () => {
    const initial = callsPage();
    initial.calls!.rows = [];
    initial.calls = { ...initial.calls!, page: 1, total: 0, total_pages: 0 };
    await act(async () => render(<CallsPage initial={initial} />, container));
    expect(container.querySelector("[data-testid='empty-state']")?.textContent).toContain("No calls in this range");
    expect(container.textContent).toContain("Send an OpenAI- or Anthropic-compatible request");
    expect(container.querySelector("section.card")).not.toBeNull();
    expect(container.querySelector("[data-testid='filter-window-total']")?.textContent).toBe(" · 0 calls in this filter window");
    expect(container.querySelector("button.btn-outline-secondary")?.textContent).toContain("Reset filters");
    expect(container.textContent).not.toContain("Page 1 of");
  });

  test("navigation shows an accessible skeleton, then resolves to rows", async () => {
    let release!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => { release = resolve; });
    const fetchMock = mock(async () => pending);
    await act(async () => render(<CallsPage initial={callsPage()} fetchImpl={fetchMock as unknown as typeof fetch} />, container));
    const select = container.querySelector<HTMLSelectElement>("select[aria-label='Model filter']")!;
    await act(async () => {
      select.value = "fast";
      select.dispatchEvent(new Event("change", { bubbles: true }));
    });
    expect(container.querySelector("[data-testid='loading-skeleton']")).not.toBeNull();
    expect(container.querySelector("[aria-busy='true']")).not.toBeNull();
    expect(container.querySelector("tbody")).toBeNull();
    await act(async () => {
      release(jsonResponse(callsPage()));
      await tick();
      await tick();
    });
    expect(container.querySelector("[data-testid='loading-skeleton']")).toBeNull();
    expect(container.querySelectorAll("tbody tr")).toHaveLength(1);
  });

  test("refresh errors keep prior rows and expose role alert", async () => {
    const fetchMock = mock(async () => jsonResponse({ error: "unavailable" }, 500));
    await act(async () => render(<CallsPage initial={callsPage()} fetchImpl={fetchMock as unknown as typeof fetch} />, container));
    const select = container.querySelector<HTMLSelectElement>("select[aria-label='Model filter']")!;
    await act(async () => {
      select.value = "fast";
      select.dispatchEvent(new Event("change", { bubbles: true }));
      await tick();
      await tick();
    });
    expect(container.querySelector("[role='alert']")?.textContent).toContain("HTTP 500");
    expect(container.querySelectorAll("tbody tr")).toHaveLength(1);
    expect(container.querySelector("[data-testid='loading-skeleton']")).toBeNull();
  });

  test("keyset loading keeps the focused pagination link mounted", async () => {
    const initial = callsPage();
    initial.calls = { ...initial.calls!, page: 0, total: 0, total_pages: 0, page_size: 0, max_offset: 0 };
    initial.calls!.next = `/calls?before=${initial.calls!.rows[0]!.id}`;
    const updated = callsPage();
    updated.calls = { ...updated.calls!, page: 0, total: 0, total_pages: 0, page_size: 0, max_offset: 0 };
    updated.calls!.prev = `/calls?after=${updated.calls!.rows[0]!.id}`;
    let release!: (response: Response) => void;
    const pending = new Promise<Response>((resolve) => { release = resolve; });
    await act(async () => render(<CallsPage initial={initial} fetchImpl={mock(async () => pending) as unknown as typeof fetch} />, container));
    const next = container.querySelector<HTMLAnchorElement>("a[aria-label='Next page']")!;
    next.focus();
    await act(async () => {
      next.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }));
    });
    expect(container.querySelector("[data-testid='loading-skeleton']")).not.toBeNull();
    expect(document.activeElement).toBe(next);
    await act(async () => {
      release(jsonResponse(updated));
      await tick();
      await tick();
    });
    expect(container.querySelector("[data-testid='loading-skeleton']")).toBeNull();
    expect(document.activeElement).toBe(next);
  });

  test("slash, j/k and Enter provide keyboard navigation", async () => {
    const initial = callsPage();
    const second = { ...testCall, id: "01J4ZQ7K6N4W8F3R2T5Y8M9P0B", model: "reasoning", has_detail: true, detail_url: "/calls/second" };
    initial.calls!.rows = [initial.calls!.rows[0]!, second];
    const assignDescriptor = Object.getOwnPropertyDescriptor(window.location, "assign");
    const assign = mock(() => undefined);
    Object.defineProperty(window.location, "assign", { configurable: true, value: assign });
    try {
      await act(async () => render(<CallsPage initial={initial} />, container));
      await act(async () => { window.dispatchEvent(new KeyboardEvent("keydown", { key: "/", bubbles: true, cancelable: true })); });
      const search = container.querySelector<HTMLInputElement>("#calls-search")!;
      expect(document.activeElement).toBe(search);
      await act(async () => { search.blur(); });

      await act(async () => { window.dispatchEvent(new KeyboardEvent("keydown", { key: "j", bubbles: true, cancelable: true })); });
      const rows = container.querySelectorAll<HTMLTableRowElement>("tbody tr[data-call-id]");
      expect(document.activeElement).toBe(rows[0]);
      expect(rows[0]!.tabIndex).toBe(0);
      await act(async () => { window.dispatchEvent(new KeyboardEvent("keydown", { key: "j", bubbles: true, cancelable: true })); });
      expect(document.activeElement).toBe(rows[1]);
      await act(async () => { window.dispatchEvent(new KeyboardEvent("keydown", { key: "k", bubbles: true, cancelable: true })); });
      expect(document.activeElement).toBe(rows[0]);
      await act(async () => { window.dispatchEvent(new KeyboardEvent("keydown", { key: "j", bubbles: true, cancelable: true })); });
      expect(document.activeElement).toBe(rows[1]);
      await act(async () => { rows[1]!.dispatchEvent(new KeyboardEvent("keydown", { key: "Enter", bubbles: true, cancelable: true })); });
      expect(assign).toHaveBeenCalledWith("/calls/second");
    } finally {
      if (assignDescriptor) Object.defineProperty(window.location, "assign", assignDescriptor);
    }
  });

  test("page search shows a recoverable no-match state", async () => {
    await act(async () => render(<CallsPage initial={callsPage()} />, container));
    const search = container.querySelector<HTMLInputElement>("#calls-search")!;
    await act(async () => {
      search.value = "does-not-exist";
      search.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(container.querySelector("[data-testid='empty-state']")?.textContent).toContain("No matches on this page");
    await act(async () => container.querySelector<HTMLButtonElement>("button.btn-outline-secondary")!.click());
    expect(container.querySelectorAll("tbody tr[data-call-id]")).toHaveLength(1);
  });
});
