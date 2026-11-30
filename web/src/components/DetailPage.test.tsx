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
