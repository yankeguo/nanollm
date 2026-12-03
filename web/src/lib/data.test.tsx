import "../test/dom";
import { afterEach, beforeEach, describe, expect, mock, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import { fetchPage, usePageData } from "./data";
import { callsPage, jsonResponse, pageData } from "../test/fixtures";

const tick = () => new Promise((resolve) => setTimeout(resolve, 0));

function redirectedLoginResponse(body = "<html>login</html>"): Response {
  const response = new Response(body, { status: 200, headers: { "Content-Type": "text/html" } });
  Object.defineProperties(response, {
    redirected: { configurable: true, value: true },
    url: { configurable: true, value: "https://admin.example.com/login" },
  });
  return response;
}

describe("shared page data", () => {
  let assign: ReturnType<typeof mock>;
  let assignDescriptor: PropertyDescriptor | undefined;
  let container: HTMLDivElement;

  beforeEach(() => {
    window.history.replaceState({}, "", "/calls");
    assignDescriptor = Object.getOwnPropertyDescriptor(window.location, "assign");
    assign = mock(() => undefined);
    Object.defineProperty(window.location, "assign", { configurable: true, value: assign });
    container = document.createElement("div");
    document.body.appendChild(container);
  });

  afterEach(async () => {
    await act(async () => render(null, container));
    container.remove();
    if (assignDescriptor) Object.defineProperty(window.location, "assign", assignDescriptor);
    mock.restore();
  });

  test("fetchPage redirects on HTTP 401 instead of parsing an error body", async () => {
    const fetchMock = mock(async () => new Response("expired", { status: 401 }));
    await expect(fetchPage("/calls", fetchMock as unknown as typeof fetch)).rejects.toThrow("admin session expired");
    expect(assign).toHaveBeenCalledTimes(1);
    expect(assign).toHaveBeenCalledWith("/login");
  });

  test("fetchPage defensively detects a followed redirect to login HTML", async () => {
    const fetchMock = mock(async () => redirectedLoginResponse());
    await expect(fetchPage("/calls", fetchMock as unknown as typeof fetch)).rejects.toThrow("admin session expired");
    expect(assign).toHaveBeenCalledWith("/login");
  });

  test("usePageData navigation also handles an expired session", async () => {
    const fetchMock = mock(async () => new Response("expired", { status: 401 }));
    function Harness() {
      const { error, navigate } = usePageData(callsPage(), fetchMock as unknown as typeof fetch);
      return <><button onClick={() => navigate("/calls?page=2")}>next</button><span>{error}</span></>;
    }
    await act(async () => render(<Harness />, container));
    await act(async () => {
      container.querySelector("button")!.dispatchEvent(new MouseEvent("click", { bubbles: true, button: 0 }));
      await tick();
      await tick();
    });
    expect(assign).toHaveBeenCalledWith("/login");
    expect(container.querySelector("span")?.textContent).toContain("admin session expired");
  });

  test("usePageData pushes real history entries and popstate fetches without another push", async () => {
    window.history.replaceState({}, "", "/usage");
    const initial = pageData("usage");
    const updated = { ...pageData("usage"), title: "updated usage" };
    let requests = 0;
    const fetchMock = mock(async (_input: RequestInfo | URL, _init?: RequestInit) => {
      requests++;
      return jsonResponse(requests === 1 ? updated : initial);
    });
    const pushStateDescriptor = Object.getOwnPropertyDescriptor(window.history, "pushState");
    const pushState = mock(window.history.pushState.bind(window.history));
    Object.defineProperty(window.history, "pushState", { configurable: true, writable: true, value: pushState });
    function Harness() {
      const { data, navigate } = usePageData(initial, fetchMock as unknown as typeof fetch);
      return <><button onClick={() => navigate("/usage?range=30d&tz=Asia%2FShanghai")}>30 days</button><span>{data.title}</span></>;
    }
    try {
      await act(async () => render(<Harness />, container));
      await act(async () => {
        container.querySelector("button")!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true, button: 0 }));
        await tick();
        await tick();
      });

      const url = "/usage?range=30d&tz=Asia%2FShanghai";
      expect(pushState).toHaveBeenCalledTimes(1);
      expect(pushState).toHaveBeenCalledWith({ nanollm: true }, "", url);
      expect(window.location.pathname + window.location.search).toBe(url);
      expect(fetchMock.mock.calls[0]?.[0]).toBe(url);
      expect(fetchMock.mock.calls[0]?.[1]?.headers).toEqual({ Accept: "application/json" });
      expect(fetchMock.mock.calls[0]?.[1]?.credentials).toBe("same-origin");
      expect(container.querySelector("span")?.textContent).toBe("updated usage");

      await act(async () => {
        window.history.back();
        await tick();
        await tick();
      });
      expect(window.location.pathname + window.location.search).toBe("/usage");
      expect(fetchMock).toHaveBeenCalledTimes(2);
      expect(fetchMock.mock.calls[1]?.[0]).toBe("/usage");
      expect(pushState).toHaveBeenCalledTimes(1);
      expect(container.querySelector("span")?.textContent).toBe(initial.title);
    } finally {
      if (pushStateDescriptor) Object.defineProperty(window.history, "pushState", pushStateDescriptor);
    }
  });

  test("ordinary JSON responses still parse without a redirect", async () => {
    const expected = callsPage();
    const fetchMock = mock(async () => jsonResponse(expected));
    await expect(fetchPage("/calls", fetchMock as unknown as typeof fetch)).resolves.toEqual(expected);
    expect(assign).toHaveBeenCalledTimes(0);
  });

  test("failed usePageData navigation does not push the failed URL into history", async () => {
    window.history.replaceState({}, "", "/usage");
    const fetchMock = mock(async () => new Response("server error", { status: 500 }));
    function Harness() {
      const { error, navigate } = usePageData(pageData("usage"), fetchMock as unknown as typeof fetch);
      return <><button onClick={() => navigate("/usage?range=30d")}>30d</button><span>{error}</span></>;
    }
    await act(async () => render(<Harness />, container));
    await act(async () => {
      container.querySelector("button")!.dispatchEvent(new MouseEvent("click", { bubbles: true, button: 0 }));
      await tick();
      await tick();
    });
    expect(window.location.pathname + window.location.search).toBe("/usage");
    expect(container.querySelector("span")?.textContent).toContain("HTTP 500");
  });
});
