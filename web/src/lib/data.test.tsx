import "../test/dom";
import { afterEach, beforeEach, describe, expect, mock, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import { fetchPage, usePageData } from "./data";
import { callsPage, jsonResponse } from "../test/fixtures";

const tick = () => new Promise((resolve) => setTimeout(resolve, 0));

function redirectedLoginResponse(body = "<html>login</html>"): Response {
  const response = new Response(body, { status: 200, headers: { "Content-Type": "text/html" } });
  Object.defineProperties(response, {
    redirected: { configurable: true, value: true },
    url: { configurable: true, value: "https://admin.example.com/login" },
  });
  return response;
}

describe("admin session expiration", () => {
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

  test("ordinary JSON responses still parse without a redirect", async () => {
    const expected = callsPage();
    const fetchMock = mock(async () => jsonResponse(expected));
    await expect(fetchPage("/calls", fetchMock as unknown as typeof fetch)).resolves.toEqual(expected);
    expect(assign).toHaveBeenCalledTimes(0);
  });
});
