import "../test/dom";
import { afterEach, describe, expect, mock, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import { DetailPage } from "../pages/DetailPage";
import { CallFiles } from "./CallFiles";
import { CopyButton } from "./CopyButton";
import { JsonView } from "./JsonView";
import { PlainTextView, VirtualText } from "./PlainTextView";
import { detailPreviewLimit } from "../lib/preview";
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
    expect(result.text).toBe('{"message":"from-s3"}');
    expect(result.retried).toBe(false);
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(String(fetchMock.mock.calls[0]?.[0])).toStartWith("https://public.example.com/");
    expect(fetchMock.mock.calls[0]?.[1]?.credentials).toBe("omit");
    expect(String(fetchMock.mock.calls[0]?.[0])).not.toContain("/calls/01J4ZQ7K6N4W8F3R2T5Y8M9P0A?");
  });

  test("403 refreshes metadata and retries the replacement URL exactly once", async () => {
    const next = detailPage();
    next.detail = { ...testDetail, request_url: "https://public.example.com/archive/calls/test/request.txt?signature=fresh" };
    const fetchMock = mock(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.includes("signature=test")) return new Response("expired", { status: 403 });
      if (url.startsWith("/calls/")) return jsonResponse(next);
      if (url.includes("signature=fresh")) return new Response('{"fresh":true}', { status: 200 });
      throw new Error(`unexpected URL: ${url}`);
    });
    const result = await fetchDetailBody("request", testDetail, "/calls/01J4ZQ7K6N4W8F3R2T5Y8M9P0A", fetchMock as unknown as typeof fetch);
    expect(result.retried).toBe(true);
    expect(result.text).toContain('"fresh":true');
    expect(fetchMock).toHaveBeenCalledTimes(3);
    expect(fetchMock.mock.calls.filter((call) => String(call[0]).startsWith("/calls/"))).toHaveLength(1);
  });

  test("concurrent 403 retries share one in-flight metadata refresh", async () => {
    const next = detailPage();
    next.detail = {
      ...testDetail,
      request_url: "https://public.example.com/archive/calls/test/request.txt?signature=fresh",
      response_url: "https://public.example.com/archive/calls/test/response.txt?signature=fresh",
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
    next.detail = { ...testDetail, request_url: "https://public.example.com/archive/calls/test/request.txt?signature=fresh" };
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
    next.detail = { ...testDetail, request_url: "https://public.example.com/archive/calls/test/request.txt?signature=fresh" };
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
    expect(container.querySelector(".error-card[role='alert']")?.textContent).toContain("detail data is missing");
    expect(container.querySelector(".error-card a.btn")?.getAttribute("href")).toBe("/calls");
    expect(container.querySelector(".error-card a")?.textContent).toContain("Back to Calls");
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
    const internal = { ...testDetail, request_url: "http://internal.example.com:9000/bucket/request.txt?signature=test" };
    const fetchMock = mock(async () => new Response('{"must":"not load"}'));
    await expect(fetchDetailBody("request", internal, "/calls/id", fetchMock as unknown as typeof fetch)).rejects.toThrow("configured public origin");
    expect(fetchMock).toHaveBeenCalledTimes(0);
  });

  test("request and response loading settle independently", async () => {
    let releaseRequest!: (response: Response) => void;
    const pendingRequest = new Promise<Response>((resolve) => { releaseRequest = resolve; });
    const fetchMock = mock(async (input: RequestInfo | URL) => {
      if (String(input).includes("request.txt")) return pendingRequest;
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
    const pending = container.querySelector("section[aria-label='Request JSON']");
    expect(pending?.textContent).toContain("Loading request");
    expect(pending?.querySelector("[role='status']")).not.toBeNull();
    expect(pending?.querySelectorAll(".skeleton").length).toBeGreaterThan(0);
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
        { sha256: "c".repeat(64), name: "clip.mp4", mime_type: "video/mp4", size: 3000000, kind: "video", url: "https://public.example.com/files/clip.mp4" },
        { sha256: "d".repeat(64), name: "voice.mp3", mime_type: "audio/mpeg", size: 4000000, kind: "audio", url: "https://public.example.com/files/voice.mp3" },
      ]} />, container);
      expect(container.querySelector("img")?.getAttribute("src")).toBe("https://public.example.com/files/image.png");
      expect(container.querySelector("video")?.getAttribute("src")).toBe("https://public.example.com/files/clip.mp4");
      expect(container.querySelector("audio")?.getAttribute("src")).toBe("https://public.example.com/files/voice.mp3");
      expect(container.querySelector("a[download][href='https://public.example.com/files/large.bin']")).not.toBeNull();
      expect(container.querySelector("a[download][href='https://public.example.com/files/image.png']")).not.toBeNull();
      expect(container.querySelector(".attachment-preview")).not.toBeNull();
      expect(container.querySelector(".card .card-body .card-title")).not.toBeNull();
      expect(container.querySelectorAll("a.btn[download]")).toHaveLength(4);
      expect(container.textContent).toContain("image.png");
      expect(container.textContent).toContain("image/png · 976.6 KiB");
      expect(container.textContent).toContain("large.bin");
      expect(container.textContent).toContain("1.9 MiB");
      expect(fetchMock).toHaveBeenCalledTimes(0);
      render(null, container);
    } finally {
      globalThis.fetch = originalFetch;
    }
  });
});

describe("detail interaction and information architecture", () => {
  const image = { sha256: "a".repeat(64), name: "image.png", mime_type: "image/png", size: 1000000, kind: "image" as const, url: "https://public.example.com/files/image.png" };

  test("copy success shows check and copied text and announces it through aria-live", async () => {
    const descriptor = Object.getOwnPropertyDescriptor(navigator, "clipboard");
    const writeText = mock(async (_text: string) => {});
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    const container = document.createElement("div");
    document.body.appendChild(container);
    try {
      await act(async () => render(<CopyButton text="copy me" />, container));
      const button = container.querySelector<HTMLButtonElement>("button.copybtn")!;
      await act(async () => {
        button.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
        await tick();
      });
      expect(writeText).toHaveBeenCalledWith("copy me");
      expect(button.textContent).toContain("copied");
      expect(button.querySelector("span")?.getAttribute("class")).toContain("check");
      expect(container.querySelector("[role='status'][aria-live='polite']")?.textContent).toBe("Copied to clipboard.");
    } finally {
      await act(async () => render(null, container));
      if (descriptor) Object.defineProperty(navigator, "clipboard", descriptor);
    }
  });

  test("copy failure has understandable visible and aria-live feedback without internal errors", async () => {
    const descriptor = Object.getOwnPropertyDescriptor(navigator, "clipboard");
    const writeText = mock(async (_text: string) => { throw new Error("internal permission diagnostic"); });
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    const container = document.createElement("div");
    document.body.appendChild(container);
    try {
      await act(async () => render(<CopyButton text="copy me" />, container));
      const button = container.querySelector<HTMLButtonElement>("button.copybtn")!;
      await act(async () => {
        button.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true }));
        await tick();
      });
      expect(button.textContent).toContain("copy failed");
      const live = container.querySelector("[role='status'][aria-live='polite']");
      expect(live?.textContent).toContain("Copy failed");
      expect(live?.textContent).toContain("copy it manually");
      expect(container.textContent).not.toContain("internal permission diagnostic");
    } finally {
      await act(async () => render(null, container));
      if (descriptor) Object.defineProperty(navigator, "clipboard", descriptor);
    }
  });

  test("JsonView highlights every token type without native folding or HTML injection", async () => {
    const container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => render(<JsonView text={'{"message":"<img src=x onerror=alert(1)>","count":2,"ok":true,"nothing":null}'} />, container));
    expect(container.querySelector(".codebox")).not.toBeNull();
    expect(container.querySelector(".json-key")?.textContent).toBe('"message":');
    expect(container.querySelector(".json-string")?.textContent).toContain("<img src=x onerror=alert(1)>");
    expect(container.querySelector(".json-number")?.textContent).toBe("2");
    expect(container.querySelector(".json-boolean")?.textContent).toBe("true");
    expect(container.querySelector(".json-null")?.textContent).toBe("null");
    expect(container.querySelector("img")).toBeNull();
    expect(container.querySelector("details")).toBeNull();
    expect(container.querySelector("summary")).toBeNull();
    // Negative control: restoring <details>/<summary> fails both assertions.
    await act(async () => render(null, container));
  });

  test("large JSON exposes every entry through bounded virtual rows instead of batches", async () => {
    const container = document.createElement("div");
    document.body.appendChild(container);
    const raw = JSON.stringify({ items: Array.from({ length: 2000 }, (_, index) => ({ index, value: `payload-${index}` })) });
    await act(async () => render(<JsonView text={raw} />, container));
    const viewport = container.querySelector<HTMLElement>("[data-testid='json-formatted']")!;
    expect(container.querySelectorAll(".json-line").length).toBeLessThanOrEqual(40);
    expect(Number(viewport.getAttribute("data-total-rows"))).toBeGreaterThan(8000);
    expect(container.textContent).not.toContain("payload-1999");
    expect(container.querySelector("button.copybtn")).not.toBeNull();
    expect([...container.querySelectorAll("button")].some((button) => button.textContent?.includes("Show more"))).toBe(false);
    await act(async () => {
      viewport.scrollTop = (Number(viewport.getAttribute("data-total-rows")) - 1) * 24;
      viewport.dispatchEvent(new Event("scroll", { bubbles: true }));
    });
    expect(container.textContent).toContain("payload-1999");
    expect(container.querySelectorAll(".json-line").length).toBeLessThanOrEqual(40);
    expect(container.querySelector("details")).toBeNull();
    await act(async () => render(null, container));
  });

  test("streaming responses are event blocks detected from content while requests remain structured JSON", async () => {
    const detail = { ...testDetail, call: { ...testCall, response_mode: "json" } };
    const fetchMock = mock(async (input: RequestInfo | URL) => String(input).includes("request.txt")
      ? new Response('{"model":"fast","stream":true,"messages":[]}')
      : new Response('data: {"choices":[{"delta":{"content":"hello"}}]}\n\ndata: [DONE]\n\n'));
    const container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => {
      render(<DetailPage initial={{ ...pageData("detail"), detail }} fetchImpl={fetchMock as unknown as typeof fetch} />, container);
    });
    await act(async () => {
      for (let i = 0; i < 20; i++) await tick();
    });
    const request = container.querySelector("section[aria-label='Request JSON']");
    const response = container.querySelector("section[aria-label='Response SSE stream']");
    expect(request?.querySelector("[data-testid='json-view']")).not.toBeNull();
    expect(request?.querySelector(".json-key")).not.toBeNull();
    expect(response?.querySelector("[data-testid='stream-view']")).not.toBeNull();
    expect(response?.querySelectorAll("[data-testid='stream-event']")).toHaveLength(1);
    expect(response?.querySelectorAll("[data-testid='stream-delta']")).toHaveLength(1);
    expect(response?.querySelector("[data-testid='stream-delta']")?.textContent).toContain("hello");
    expect(response?.querySelector("[data-testid='stream-done']")).not.toBeNull();
    expect(response?.querySelector("[data-testid='stream-protocol']")?.textContent).toBe("OpenAI chat completions");
    // Negative controls: routing every body through JsonView fails the event
    // assertions; downgrading requests fails the request JSON key assertion.
    await act(async () => render(null, container));
  });

  test("non-streaming request and response keep JSON highlighting", async () => {
    const fetchMock = mock(async (input: RequestInfo | URL) => String(input).includes("request.txt")
      ? new Response('{"request":true}') : new Response('{"response":true}'));
    const container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => {
      render(<DetailPage initial={detailPage()} fetchImpl={fetchMock as unknown as typeof fetch} />, container);
    });
    await act(async () => {
      for (let i = 0; i < 20; i++) await tick();
    });
    expect(container.querySelector("section[aria-label='Request JSON'] .json-key")).not.toBeNull();
    expect(container.querySelector("section[aria-label='Response JSON'] .json-key")).not.toBeNull();
    expect(container.querySelector("[data-testid='plain-text-view']")).toBeNull();
    await act(async () => render(null, container));
  });

  test("NDJSON and unknown text responses use their content-specific fallbacks", async () => {
    for (const tc of [
      { body: '{"message":{"content":"Hi"},"done":false}\n{"done":true}\n', label: "Response NDJSON stream", selector: "[data-testid='stream-view']" },
      { body: "not JSON\nnot SSE\njust text", label: "Response plain text", selector: "[data-testid='plain-text-view']" },
    ]) {
      const detail = { ...testDetail, call: { ...testCall, response_mode: "sse" } };
      const fetchMock = mock(async (input: RequestInfo | URL) => String(input).includes("request.txt")
        ? new Response('{"request":true}') : new Response(tc.body));
      const container = document.createElement("div");
      document.body.appendChild(container);
      await act(async () => render(<DetailPage initial={{ ...pageData("detail"), detail }} fetchImpl={fetchMock as unknown as typeof fetch} />, container));
      await act(async () => { for (let i = 0; i < 20; i++) await tick(); });
      const response = container.querySelector(`section[aria-label='${tc.label}']`);
      expect(response?.querySelector(tc.selector)).not.toBeNull();
      await act(async () => render(null, container));
    }
  });

  test("large plain text renders a bounded preview and expands without losing content", async () => {
    const tail = "COMPLETE-STREAM-TAIL";
    const raw = "x".repeat(detailPreviewLimit + 128) + tail;
    const container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => render(<PlainTextView text={raw} />, container));
    let preview = container.querySelector<HTMLElement>("[data-testid='plain-text-content']")!;
    expect(preview.getAttribute("data-preview-complete")).toBe("false");
    expect(preview.getAttribute("data-total-rows")).toBe("2048");
    expect(container.querySelectorAll(".plain-line").length).toBeLessThanOrEqual(40);
    expect(container.textContent).not.toContain(tail);
    expect(container.querySelector("button.copybtn")).not.toBeNull();
    await act(async () => container.querySelector<HTMLButtonElement>("button:not(.copybtn)")!.click());
    preview = container.querySelector<HTMLElement>("[data-testid='plain-text-content']")!;
    expect(preview.getAttribute("data-preview-complete")).toBe("true");
    expect(Number(preview.getAttribute("data-total-rows"))).toBeGreaterThan(2048);
    await act(async () => {
      preview.scrollTop = (Number(preview.getAttribute("data-total-rows")) - 1) * 24;
      preview.dispatchEvent(new Event("scroll", { bubbles: true }));
    });
    expect(container.textContent).toContain(tail);
    await act(async () => container.querySelector<HTMLButtonElement>("button:not(.copybtn)")!.click());
    expect(container.querySelector("[data-testid='plain-text-content']")?.getAttribute("data-preview-complete")).toBe("false");
    expect(container.querySelector(".plain-line")?.getAttribute("data-row")).toBe("0");
    await act(async () => render(null, container));
  });

  test("virtual rows never split a surrogate pair across visible rows", async () => {
    const container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => render(<VirtualText text={`${"x".repeat(2047)}😀tail`} />, container));
    const rows = container.querySelectorAll(".plain-line");
    expect(rows[0]?.textContent).toBe("x".repeat(2047));
    expect(rows[1]?.textContent).toBe("😀tail");
    expect(container.textContent).not.toContain("�");
    await act(async () => render(null, container));
  });

  test("3 MiB JSON is structured by default without a truncation notice", async () => {
    const raw = JSON.stringify({ data: "x".repeat(3 * 1024 * 1024), tail: "VISIBLE-3MIB" });
    const container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => render(<JsonView text={raw} />, container));
    expect(container.querySelector("[data-testid='json-view']")).not.toBeNull();
    expect(container.querySelector("[data-testid='json-formatted']")?.getAttribute("data-total-rows")).toBe("1540");
    expect(container.querySelectorAll(".json-line").length).toBeLessThanOrEqual(40);
    expect(container.querySelector("details")).toBeNull();
    expect(container.querySelector("[data-testid='preview-truncation']")).toBeNull();
    const viewport = container.querySelector<HTMLElement>("[data-testid='json-formatted']")!;
    await act(async () => {
      viewport.scrollTop = (Number(viewport.getAttribute("data-total-rows")) - 1) * 24;
      viewport.dispatchEvent(new Event("scroll", { bubbles: true }));
    });
    expect(container.textContent).toContain("VISIBLE-3MIB");
    // Negative control: a 256 KiB limit would show the truncation UI instead.
    await act(async () => render(null, container));
  });

  test("over-4 MiB invalid JSON expands as plain text after a failed structured parse", async () => {
    const raw = `${"x".repeat(detailPreviewLimit + 16)}INVALID-TAIL`;
    const container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => render(<JsonView text={raw} />, container));
    expect(container.querySelector("[data-testid='plain-text-content']")?.getAttribute("data-preview-complete")).toBe("false");
    await act(async () => {
      [...container.querySelectorAll<HTMLButtonElement>("button")].find((button) => button.textContent?.includes("Show full response"))!.click();
    });
    expect(container.querySelector("[data-testid='plain-text-content']")?.getAttribute("data-preview-complete")).toBe("true");
    const viewport = container.querySelector<HTMLElement>("[data-testid='plain-text-content']")!;
    await act(async () => {
      viewport.scrollTop = (Number(viewport.getAttribute("data-total-rows")) - 1) * 24;
      viewport.dispatchEvent(new Event("scroll", { bubbles: true }));
    });
    expect(container.textContent).toContain("INVALID-TAIL");
    await act(async () => render(null, container));
  });

  test("over-4 MiB JSON previews then expands and always copies the complete body", async () => {
    const raw = JSON.stringify({ data: "x".repeat(5 * 1024 * 1024), tail: "COMPLETE-5MIB-TAIL" });
    const descriptor = Object.getOwnPropertyDescriptor(navigator, "clipboard");
    const writeText = mock(async (_text: string) => {});
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    const container = document.createElement("div");
    document.body.appendChild(container);
    try {
      await act(async () => render(<JsonView text={raw} />, container));
      expect(container.querySelector("[data-testid='plain-text-view']")).not.toBeNull();
      expect(container.querySelector("[data-testid='preview-truncation']")?.textContent).toContain("4.00 MiB");
      expect(container.textContent).not.toContain("COMPLETE-5MIB-TAIL");
      await act(async () => {
        container.querySelector<HTMLButtonElement>("button.copybtn")!.click();
        await tick();
      });
      expect(writeText).toHaveBeenCalledWith(raw);
      await act(async () => {
        const buttons = Array.from(container.querySelectorAll<HTMLButtonElement>("button"));
        buttons.find((button) => button.textContent?.includes("Show full response"))!.click();
      });
      expect(container.querySelector("[data-testid='json-view']")).not.toBeNull();
      expect(container.querySelector("details")).toBeNull();
      expect(container.querySelector("[data-testid='json-formatted']")?.getAttribute("data-total-rows")).toBe("2564");
      const viewport = container.querySelector<HTMLElement>("[data-testid='json-formatted']")!;
      await act(async () => {
        viewport.scrollTop = (Number(viewport.getAttribute("data-total-rows")) - 1) * 24;
        viewport.dispatchEvent(new Event("scroll", { bubbles: true }));
      });
      expect(container.textContent).toContain("COMPLETE-5MIB-TAIL");
    } finally {
      await act(async () => render(null, container));
      if (descriptor) Object.defineProperty(navigator, "clipboard", descriptor);
    }
  });

  test("orders overview, request, response, then attachments and preserves the filtered cursor back URL", async () => {
    const backURL = "/calls?before=01J4ZQ7K6N4W8F3R2T5Y8M9P0A&model=fast&range=7d";
    const detail = { ...testDetail, back_url: backURL, request_url: "", response_url: "", files: [image] };
    const container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => render(<DetailPage initial={{ ...pageData("detail"), detail }} />, container));
    expect(container.querySelector("nav[aria-label='Breadcrumb'] a.btn")?.getAttribute("href")).toBe(backURL);
    const main = container.querySelector("main")!;
    const labels = Array.from(main.children).filter((child) => child.tagName === "SECTION").map((section) => section.getAttribute("aria-label"));
    expect(labels).toEqual(["Call overview", "Request JSON", "Response JSON", "Attachments"]);
    expect(container.querySelector("section[aria-label='Call overview'].card .card-body")).not.toBeNull();
    expect(container.querySelector("section[aria-label='Call overview'] .page-title")?.textContent).toContain(testCall.id);
    expect(container.querySelector("section[aria-label='Request JSON'] .codebox")).toBeNull();
    expect(container.querySelector("section[aria-label='Response JSON'] .empty")).not.toBeNull();
    await act(async () => render(null, container));
  });

  test("separates token composition from numeric metadata without repeating the output value", async () => {
    const detail = { ...testDetail, request_url: "", response_url: "" };
    const container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => render(<DetailPage initial={{ ...pageData("detail"), detail }} />, container));
    const overview = container.querySelector("section[aria-label='Call overview']")!;
    const field = (label: string) => Array.from(overview.querySelectorAll("dt")).find((item) => item.textContent === label)?.parentElement;
    expect(field("Input tokens")?.querySelector("dd")?.textContent).toBe("10");
    expect(field("Output tokens")?.querySelector("dd")?.textContent).toBe("5");
    expect(field("Input tokens")?.querySelector(".tokenbar")).toBeNull();
    const composition = overview.querySelector(".token-composition")!;
    expect(composition.previousElementSibling?.tagName).toBe("DL");
    expect(composition.textContent).toContain("15 total tokens");
    expect(composition.querySelector(".token-legend-output")?.textContent).toBe("Output share33%of total tokens");
    const visibleValues = Array.from(overview.querySelectorAll("dd, .token-legend-value strong, .token-composition > div > span")).map((item) => item.textContent);
    expect(visibleValues.filter((value) => value === "5")).toHaveLength(1);
    expect(composition.querySelector(".tokenbar")?.getAttribute("aria-label")).toContain("5 output (33% of 15 total tokens)");
    await act(async () => render(null, container));
  });

  test("overview exposes error, canceled, and no response states", async () => {
    const container = document.createElement("div");
    document.body.appendChild(container);
    const cases = [
      { error: "upstream exploded", http_status: 500, label: "error", className: "badge-err" },
      { error: "canceled", http_status: 200, label: "canceled", className: "badge-warn" },
      { error: "", http_status: 0, label: "no response", className: "badge-muted" },
    ];
    for (const item of cases) {
      const detail = { ...testDetail, request_url: "", response_url: "", call: { ...testCall, error: item.error, http_status: item.http_status } };
      await act(async () => render(<DetailPage initial={{ ...pageData("detail"), detail }} />, container));
      const badge = container.querySelector("section[aria-label='Call overview'] .badge");
      expect(badge?.textContent).toBe(item.label);
      expect(badge?.getAttribute("class")).toContain(item.className);
    }
    await act(async () => render(null, container));
  });

  test("body failures use an error card and missing bodies use an empty state", async () => {
    const detail = { ...testDetail, response_url: "" };
    const fetchMock = mock(async () => new Response("unavailable", { status: 500 }));
    const container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => {
      render(<DetailPage initial={{ ...pageData("detail"), detail }} fetchImpl={fetchMock as unknown as typeof fetch} />, container);
    });
    await act(async () => {
      for (let i = 0; i < 10; i++) await tick();
    });
    const request = container.querySelector("section[aria-label='Request JSON']");
    expect(fetchMock).toHaveBeenCalledTimes(1);
    expect(request?.textContent).toContain("HTTP 500");
    expect(request?.querySelector(".error-card[role='alert']")).not.toBeNull();
    expect(container.querySelector("section[aria-label='Response JSON'] .empty")?.textContent).toContain("No response body");
    await act(async () => render(null, container));
  });

  test("legacy JSON-only archives degrade to friendly unavailable panels without an error or blank page", async () => {
    const fetchMock = mock(async () => new Response("not found", { status: 404 }));
    const container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => {
      render(<DetailPage initial={detailPage()} fetchImpl={fetchMock as unknown as typeof fetch} />, container);
    });
    await act(async () => {
      for (let i = 0; i < 20; i++) await tick();
    });
    expect(container.querySelector("header")).not.toBeNull();
    expect(container.querySelectorAll("[data-testid='detail-unavailable']")).toHaveLength(2);
    expect(container.textContent).toContain("Stored request detail unavailable");
    expect(container.textContent).toContain("Stored response detail unavailable");
    expect(container.textContent).toContain("Historical .json detail objects");
    expect(container.querySelector(".error-card")).toBeNull();
    expect(container.querySelector("[data-testid='json-view']")).toBeNull();
    await act(async () => render(null, container));
  });

  test("lightbox opens a direct image, closes on Escape or backdrop, restores focus, and never fetches", async () => {
    const fetchMock = mock(async () => new Response("unexpected"));
    const originalFetch = globalThis.fetch;
    globalThis.fetch = fetchMock as unknown as typeof fetch;
    const container = document.createElement("div");
    document.body.appendChild(container);
    try {
      await act(async () => render(<CallFiles files={[image]} />, container));
      const thumbnail = container.querySelector<HTMLButtonElement>("button.attachment-preview")!;
      thumbnail.focus();
      await act(async () => thumbnail.click());
      let dialog = container.querySelector<HTMLElement>("[role='dialog']");
      expect(dialog?.getAttribute("aria-modal")).toBe("true");
      expect(dialog?.querySelector("img")?.getAttribute("src")).toBe(image.url);
      expect(document.activeElement).toBe(container.querySelector("button[aria-label='Close image preview']"));
      await act(async () => { document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true })); });
      expect(container.querySelector("[role='dialog']")).toBeNull();
      expect(document.activeElement).toBe(thumbnail);

      await act(async () => thumbnail.click());
      dialog = container.querySelector<HTMLElement>("[role='dialog']");
      await act(async () => { dialog!.dispatchEvent(new MouseEvent("click", { bubbles: true, cancelable: true })); });
      expect(container.querySelector("[role='dialog']")).toBeNull();
      expect(document.activeElement).toBe(thumbnail);
      expect(fetchMock).toHaveBeenCalledTimes(0);
    } finally {
      await act(async () => render(null, container));
      globalThis.fetch = originalFetch;
    }
  });

  test("lightbox traps basic Tab navigation and its close button restores the thumbnail focus", async () => {
    const container = document.createElement("div");
    document.body.appendChild(container);
    await act(async () => render(<CallFiles files={[image]} />, container));
    const thumbnail = container.querySelector<HTMLButtonElement>("button.attachment-preview")!;
    await act(async () => thumbnail.click());
    const dialog = container.querySelector<HTMLElement>("[role='dialog']")!;
    const close = container.querySelector<HTMLButtonElement>("button[aria-label='Close image preview']")!;
    const download = dialog.querySelector<HTMLAnchorElement>("a[download]")!;
    download.focus();
    await act(async () => { document.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", bubbles: true })); });
    expect(document.activeElement).toBe(close);
    await act(async () => { document.dispatchEvent(new KeyboardEvent("keydown", { key: "Tab", bubbles: true, shiftKey: true })); });
    expect(document.activeElement).toBe(download);
    await act(async () => close.click());
    expect(container.querySelector("[role='dialog']")).toBeNull();
    expect(document.activeElement).toBe(thumbnail);
    await act(async () => render(null, container));
  });
});
