import "../test/dom";
import { afterEach, describe, expect, mock, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import { Nav } from "./Nav";

let container: HTMLDivElement;

afterEach(async () => {
  if (container) await act(async () => render(null, container));
  container?.remove();
  mock.restore();
});

describe("Nav", () => {
  test("marks the current page and keeps logout as POST", async () => {
    container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => render(<Nav active="calls" usageURL="/usage?range=7d" callsURL="/calls?model=fast" />, container));
    expect(container.querySelector("a[aria-current='page']")?.textContent).toContain("Calls");
    expect(container.querySelector("a[aria-current='page']")?.getAttribute("href")).toBe("/calls?model=fast");
    expect(container.querySelector("form[action='/logout']")?.getAttribute("method")).toBe("post");
  });

  test("logout uses same-origin fetch so the admin Origin contract survives", async () => {
    container = document.createElement("div");
    document.body.appendChild(container);
    const fetchMock = mock(async () => new Response("", { status: 200 }));
    const originalFetch = globalThis.fetch;
    const assignDescriptor = Object.getOwnPropertyDescriptor(window.location, "assign");
    const assign = mock(() => undefined);
    globalThis.fetch = fetchMock as unknown as typeof fetch;
    Object.defineProperty(window.location, "assign", { configurable: true, value: assign });
    try {
      await act(async () => render(<Nav active="usage" usageURL="/usage" callsURL="/calls" />, container));
      const event = new Event("submit", { bubbles: true, cancelable: true });
      await act(async () => {
        container.querySelector("form[action='/logout']")!.dispatchEvent(event);
        await new Promise((resolve) => setTimeout(resolve, 0));
      });
      expect(event.defaultPrevented).toBe(true);
      expect(fetchMock).toHaveBeenCalledWith("/logout", { method: "POST", credentials: "same-origin" });
      expect(assign).toHaveBeenCalledWith("/login");
    } finally {
      globalThis.fetch = originalFetch;
      if (assignDescriptor) Object.defineProperty(window.location, "assign", assignDescriptor);
    }
  });

  test("mobile menu exposes expanded state and closes on Escape", async () => {
    container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => render(<Nav active="usage" usageURL="/usage" callsURL="/calls" />, container));
    const toggle = container.querySelector<HTMLButtonElement>("button[aria-controls='mobile-navigation']")!;
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    await act(async () => toggle.click());
    expect(toggle.getAttribute("aria-expanded")).toBe("true");
    expect(container.querySelector("#mobile-navigation")).not.toBeNull();
    container.querySelector<HTMLElement>("#mobile-navigation a")!.focus();
    await act(async () => { window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); });
    expect(container.querySelector("#mobile-navigation")).toBeNull();
    expect(toggle.getAttribute("aria-expanded")).toBe("false");
    expect(document.activeElement).toBe(toggle);
  });
});
