import "../test/dom";
import { afterEach, describe, expect, mock, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import { DetailPage } from "../pages/DetailPage";
import { CallFiles } from "./CallFiles";
import { fetchDetailBody } from "../lib/detail";
import { pageData, jsonResponse, testCall, testDetail } from "../test/fixtures";

const tick = () => new Promise((resolve) => setTimeout(resolve, 0));
const detailPage = () => ({ ...pageData("detail"), detail: testDetail });

afterEach(() => {
  document.body.innerHTML = "";
  mock.restore();
});

describe("detail direct object-storage bodies", () => {
  test("fetches public S3 directly and never asks the admin endpoint for a body", async () => {
    const fetchMock = mock(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response('{"message":"from-s3"}', { status: 200 }));
    const result = await fetchDetailBody("request", testDetail, "/calls/01J4ZQ7K6N4W8F3R2T5Y8M9P0A", fetchMock as unknown as typeof fetch);
    expect(result.text).toBe('{\n  "message": "from-s3"\n}');
    expect(result.retried).toBe(false);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(String(fetchMock.mock.calls[0]?.[0])).toStartWith("https://public.example.com/");
    expect(fetchMock.mock.calls[0]?.[1]?.credentials).toBe("omit");
    expect(String(fetchMock.mock.calls[0]?.[0])).not.toContain("/calls/01J4ZQ7K6N4W8F3R2T5Y8M9P0A?");
  });

  test("403 refreshes metadata and retries the replacement URL exactly once", async () => {
    const next = detailPage();
    next.detail = { ...testDetail, request_url: "https://public.example.com/archive/calls/test/request.json?signature=fresh" };
    const fetchMock = mock(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("signature=test")) return new Response("expired", { status: 403 });
      if (url.startsWith("/calls/")) return jsonResponse(next);
      if (url.includes("signature=fresh")) return new Response('{"fresh":true}', { status: 200 });
      throw new Error(`unexpected URL: ${url}`);
    });
    const result = await fetchDetailBody("request", testDetail, "/calls/01J4ZQ7K6N4W8F3R2T5Y8M9P0A", fetchMock as unknown as typeof fetch);
    expect(result.retried).toBe(true);
    expect(result.text).toContain('"fresh": true');
    expect(fetchMock).toHaveBeenCalledTimes(3);
    expect(fetchMock.mock.calls.filter((call) => String(call[0]).startsWith("/calls/"))).toHaveLength(1);
  });

  test("concurrent 403 retries share one in-flight metadata refresh", async () => {
    const next = detailPage();
    next.detail = {
      ...testDetail,
      request_url: "https://public.example.com/archive/calls/test/request.json?signature=fresh",
      response_url: "https://public.example.com/archive/calls/test/response.json?signature=fresh",
    };
    let metadataRequests = 0;
    let releaseMetadata!: (response: Response) => void;
    const metadata = new Promise<Response>((resolve) => { releaseMetadata = resolve; });
    const fetchMock = mock(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/calls/")) {
        metadataRequests++;
        return metadata.then((response) => response.clone());
      }
      if (url.includes("signature=test")) return new Response("expired", { status: 403 });
      if (url.includes("signature=fresh")) return new Response('{"fresh":true}', { status: 200 });
      throw new Error(`unexpected URL: ${url}`);
    });

    const request = fetchDetailBody("request", testDetail, "/calls/id", fetchMock as unknown as typeof fetch);
    const response = fetchDetailBody("response", testDetail, "/calls/id", fetchMock as unknown as typeof fetch);
    await tick();
    await tick();
    const requestsWhilePending = metadataRequests;
    releaseMetadata(jsonResponse(next));
    const results = await Promise.all([request, response]);
    expect(results.every((result) => result.retried)).toBe(true);
    expect(requestsWhilePending).toBe(1);
    expect(fetchMock.mock.calls.filter((call) => String(call[0]).startsWith("/calls/"))).toHaveLength(1);
  });

  test("metadata refresh failures are not cached and successful refreshes are only shared in flight", async () => {
    const next = detailPage();
    next.detail = { ...testDetail, request_url: "https://public.example.com/archive/calls/test/request.json?signature=fresh" };
    let metadataRequests = 0;
    let failMetadata = true;
    const fetchMock = mock(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/calls/")) {
        metadataRequests++;
        return failMetadata ? new Response("unavailable", { status: 500 }) : jsonResponse(next);
      }
      if (url.includes("signature=test")) return new Response("expired", { status: 403 });
      return new Response('{"fresh":true}', { status: 200 });
    });

    await expect(fetchDetailBody("request", testDetail, "/calls/id", fetchMock as unknown as typeof fetch)).rejects.toThrow("HTTP 500");
    failMetadata = false;
    await fetchDetailBody("request", testDetail, "/calls/id", fetchMock as unknown as typeof fetch);
    await fetchDetailBody("request", testDetail, "/calls/id", fetchMock as unknown as typeof fetch);
    expect(metadataRequests).toBe(3);
  });

  test("a second 403 is terminal instead of looping metadata refreshes", async () => {
    const next = detailPage();
    next.detail = { ...testDetail, request_url: "https://public.example.com/archive/calls/test/request.json?signature=fresh" };
    const fetchMock = mock(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.startsWith("/calls/")) return jsonResponse(next);
      return new Response("expired", { status: 403 });
    });
    await expect(fetchDetailBody("request", testDetail, "/calls/id", fetchMock as unknown as typeof fetch)).rejects.toThrow("HTTP 403");
    expect(fetchMock).toHaveBeenCalledTimes(3);
    expect(fetchMock.mock.calls.filter((call) => String(call[0]).startsWith("/calls/"))).toHaveLength(1);
  });

  test("body fetches receive the caller AbortSignal", async () => {
    const controller = new AbortController();
    let receivedSignal: AbortSignal | null | undefined;
    const fetchMock = mock(async (_input: RequestInfo | URL, init?: RequestInit) => {
      receivedSignal = init?.signal;
      return new Promise<Response>(() => {});
    });
    void fetchDetailBody("request", testDetail, "/calls/id", fetchMock as unknown as typeof fetch, controller.signal);
    await tick();
    expect(receivedSignal).toBe(controller.signal);
    controller.abort();
  });

  test("unmounting DetailBody aborts its pending object-storage request", async () => {
    let receivedSignal: AbortSignal | null | undefined;
    const fetchMock = mock(async (_input: RequestInfo | URL, init?: RequestInit) => {
      receivedSignal = init?.signal;
      return new Promise<Response>(() => {});
    });
    const container = document.createElement("div");
    document.body.appendChild(container);
    const detail = { ...testDetail, response_url: "" };
    await act(async () => {
      render(<DetailPage initial={{ ...pageData("detail"), detail }} fetchImpl={fetchMock as unknown as typeof fetch} />, container);
      await tick();
    });
    expect(receivedSignal).not.toBeNull();
    await act(async () => render(null, container));
    expect(receivedSignal?.aborted).toBe(true);
  });

  test("missing initial detail renders an admin error card instead of throwing", async () => {
    const container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => {
      render(<DetailPage initial={pageData("detail")} />, container);
    });
    expect(container.querySelector("header")).not.toBeNull();
    expect(container.querySelector("[role='alert']")?.textContent).toContain("detail data is missing");
  });

  test("proxied admin bodies redirect on expired sessions but direct S3 responses do not", async () => {
    const assignDescriptor = Object.getOwnPropertyDescriptor(window.location, "assign");
    const assign = mock(() => undefined);
    Object.defineProperty(window.location, "assign", { configurable: true, value: assign });
    try {
      const proxyDetail = { ...testDetail, direct: false, request_url: "/calls/id/request" };
      const expiredFetch = mock(async () => new Response("expired", { status: 401 }));
      await expect(fetchDetailBody("request", proxyDetail, "/calls/id", expiredFetch as unknown as typeof fetch)).rejects.toThrow("admin session expired");
      expect(assign).toHaveBeenCalledWith("/login");

      assign.mockClear();
      const directFetch = mock(async (_input: RequestInfo | URL, _init?: RequestInit) => new Response("unauthorized object", { status: 401 }));
      await expect(fetchDetailBody("request", testDetail, "/calls/id", directFetch as unknown as typeof fetch)).rejects.toThrow("HTTP 401");
      expect(assign).toHaveBeenCalledTimes(0);
      expect(directFetch.mock.calls[0]?.[1]?.credentials).toBe("omit");
    } finally {
      if (assignDescriptor) Object.defineProperty(window.location, "assign", assignDescriptor);
    }
  });

  test("proxied admin bodies reject followed login redirects instead of displaying HTML", async () => {
    const assignDescriptor = Object.getOwnPropertyDescriptor(window.location, "assign");
    const assign = mock(() => undefined);
    Object.defineProperty(window.location, "assign", { configurable: true, value: assign });
    try {
      const response = new Response("<html>login</html>", { status: 200, headers: { "Content-Type": "text/html" } });
      Object.defineProperties(response, {
        redirected: { configurable: true, value: true },
        url: { configurable: true, value: "https://admin.example.com/login" },
      });
      const proxyDetail = { ...testDetail, direct: false, request_url: "/calls/id/request" };
      const fetchMock = mock(async () => response);
      await expect(fetchDetailBody("request", proxyDetail, "/calls/id", fetchMock as unknown as typeof fetch)).rejects.toThrow("admin session expired");
      expect(assign).toHaveBeenCalledWith("/login");
    } finally {
      if (assignDescriptor) Object.defineProperty(window.location, "assign", assignDescriptor);
    }
  });

  test("negative control: an internal presign host is rejected before fetch", async () => {
    const internal = { ...testDetail, request_url: "http://internal.example.com:9000/bucket/request.json?signature=test" };
    const fetchMock = mock(async () => new Response('{"must":"not load"}'));
    await expect(fetchDetailBody("request", internal, "/calls/id", fetchMock as unknown as typeof fetch)).rejects.toThrow("configured public origin");
    expect(fetchMock).toHaveBeenCalledTimes(0);
  });

  test("request and response loading settle independently", async () => {
    let releaseRequest!: (response: Response) => void;
    const pendingRequest = new Promise<Response>((resolve) => { releaseRequest = resolve; });
    const fetchMock = mock(async (input: RequestInfo | URL) => {
      if (String(input).includes("request.json")) return pendingRequest;
      return new Response('{"response":"ready"}', { status: 200 });
    });
    const container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => {
      render(<DetailPage initial={detailPage()} fetchImpl={fetchMock as unknown as typeof fetch} />, container);
    });
    await act(async () => {
      for (let i = 0; i < 10; i++) await tick();
    });
    expect(container.querySelector("section[aria-label='Response JSON']")?.textContent).toContain('"response": "ready"');
    expect(container.querySelector("section[aria-label='Request JSON']")?.textContent).toContain("Loading request");
    await act(async () => {
      releaseRequest(new Response('{"request":"ready"}', { status: 200 }));
      await tick();
      await tick();
    });
    expect(container.querySelector("section[aria-label='Request JSON']")?.textContent).toContain('"request": "ready"');
    await act(async () => render(null, container));
  });

  test("attachments stay as direct media/download links and are not fetched into memory", async () => {
    const fetchMock = mock(async () => new Response("unexpected"));
    const originalFetch = globalThis.fetch;
    globalThis.fetch = fetchMock as unknown as typeof fetch;
    try {
      const container = document.createElement("div");
      document.body.appendChild(container);
      const sha = "a".repeat(64);
      render(<CallFiles files={[
        { sha256: sha, name: "image.png", mime_type: "image/png", size: 1000000, kind: "image", url: "https://public.example.com/files/image.png" },
        { sha256: "b".repeat(64), name: "large.bin", mime_type: "application/octet-stream", size: 2000000, kind: "file", url: "https://public.example.com/files/large.bin" },
      ]} />, container);
      expect(container.querySelector("img")?.getAttribute("src")).toBe("https://public.example.com/files/image.png");
      expect(container.querySelector("a[download]")?.getAttribute("href")).toBe("https://public.example.com/files/large.bin");
      expect(fetchMock).toHaveBeenCalledTimes(0);
      render(null, container);
    } finally {
      globalThis.fetch = originalFetch;
    }
  });
});
