import "../test/dom";
import { afterEach, beforeEach, describe, expect, test } from "bun:test";
import { render } from "preact";
import { act } from "preact/test-utils";
import { detectResponseKind } from "../lib/stream";
import type { ResponseKind } from "../lib/stream";
import { StreamView } from "./StreamView";
import type { StreamMode } from "./StreamView";

describe("detectResponseKind", () => {
  const cases: Array<{ name: string; text: string; hint?: string; expected: ResponseKind }> = [
    { name: "whole JSON object", text: '{"choices":[]}', hint: "sse", expected: "json" },
    { name: "JSON string containing an SSE prefix", text: '"data: not an event"', hint: "ndjson", expected: "json" },
    { name: "JSON number", text: "42", hint: "text", expected: "json" },
    { name: "SSE with CRLF and a wrong hint", text: "event: message_start\r\ndata: {\"type\":\"message_start\"}\r\n", hint: "json", expected: "sse" },
    { name: "SSE id and retry lines", text: "id: abc\nretry: 1000", expected: "sse" },
    { name: "SSE fields without a colon are valid", text: "data\n\nevent\n\n", expected: "sse" },
    { name: "NDJSON primitives and objects with a wrong hint", text: '1\n"two"\n{"three":3}', hint: "sse", expected: "ndjson" },
    { name: "plain garbage despite an SSE hint", text: "this is not a structured body", hint: "sse", expected: "text" },
    { name: "empty input despite an NDJSON hint", text: "", hint: "ndjson", expected: "text" },
    { name: "one JSON line is JSON rather than NDJSON", text: '{"one":1}\n', hint: "ndjson", expected: "json" },
    { name: "malformed NDJSON without content evidence stays text", text: "not json\nstill not json", hint: "ndjson", expected: "text" },
  ];

  for (const { name, text, hint, expected } of cases) {
    test(name, () => expect(detectResponseKind(text, hint)).toBe(expected));
  }

  test("an NDJSON hint only breaks a tie when complete JSON lines are present", () => {
    const truncated = '{"ok":true}\n{"truncated":';
    expect(detectResponseKind(truncated)).toBe("text");
    expect(detectResponseKind(truncated, "ndjson")).toBe("ndjson");
    expect(detectResponseKind(truncated, "sse")).toBe("text");
  });
});

describe("StreamView", () => {
  let container: HTMLDivElement;

  beforeEach(() => {
    container = document.createElement("div");
    document.body.appendChild(container);
  });

  afterEach(async () => {
    await act(async () => render(null, container));
    container.remove();
  });

  async function mount(text: string, mode: StreamMode) {
    await act(async () => render(<StreamView text={text} mode={mode} />, container));
  }

  test("SSE joins multiline data, renders metadata and marks [DONE]", async () => {
    const text = "event: content_block_delta\r\n"
      + "id: event-1\r\n"
      + "retry: 1500\r\n"
      + 'data: {"type":"content_block_delta",\r\n'
      + 'data: "delta":{"type":"text_delta","text":"你好"}}\r\n'
      + "\r\n"
      + "data: [DONE]\r\n";
    await mount(text, "sse");

    expect(container.querySelectorAll("[data-testid='stream-event']")).toHaveLength(2);
    expect(container.querySelectorAll("[data-testid='json-view']")).toHaveLength(1);
    expect(container.querySelector("[data-testid='stream-event']")?.textContent).toContain("event: content_block_delta");
    expect(container.querySelector("[data-testid='stream-event']")?.textContent).toContain("id: event-1");
    expect(container.querySelector("[data-testid='stream-event']")?.textContent).toContain("retry: 1500");
    expect(container.querySelector("[data-testid='stream-done']")?.textContent).toBe("[DONE]");
    expect(container.querySelector("[data-testid='stream-protocol']")?.textContent).toBe("Anthropic messages");
    expect(container.querySelector("[data-testid='stream-stats']")?.textContent).toContain("content_block_delta: 1");
    expect(container.querySelector("[data-testid='stream-stats']")?.textContent).toContain("[DONE]: 1");
  });

  test("OpenAI chat completions are identified from choices", async () => {
    await mount('data: {"id":"chatcmpl-1","choices":[{"delta":{"content":"Hi"}}]}\n\ndata: [DONE]\n\n', "sse");
    expect(container.querySelector("[data-testid='stream-protocol']")?.textContent).toBe("OpenAI chat completions");
    expect(container.querySelectorAll("[data-testid='stream-event']")).toHaveLength(2);
    expect(container.querySelector("[data-testid='stream-stats']")?.textContent).toContain("data: 1");
  });

  test("OpenAI responses are identified from response event names", async () => {
    await mount('event: response.output_text.delta\ndata: {"type":"response.output_text.delta","delta":"Hi"}\n\n', "sse");
    expect(container.querySelector("[data-testid='stream-protocol']")?.textContent).toBe("OpenAI responses");
    expect(container.querySelector("[data-testid='stream-stats']")?.textContent).toContain("response.output_text.delta: 1");
    expect(container.querySelector("[data-testid='json-view']")).not.toBeNull();
  });

  test("malformed SSE blocks retain their complete raw text instead of JSON highlighting", async () => {
    const malformed = 'data: {"broken":\nthis is not an SSE field';
    const text = `data: {"ok":true}\n\n${malformed}\n\n: keepalive only`;
    await mount(text, "sse");

    const raw = container.querySelectorAll("[data-testid='stream-raw']");
    expect(raw).toHaveLength(2);
    expect(raw[0]?.textContent).toBe(`${malformed}\n`);
    expect(raw[0]?.closest("[data-testid='stream-event']")?.querySelector("[data-testid='json-view']")).toBeNull();
    expect(raw[1]?.textContent).toBe(": keepalive only");
    expect(container.querySelectorAll("[data-testid='json-view']")).toHaveLength(1);
    expect(container.textContent).toContain("this is not an SSE field");
  });

  test("NDJSON highlights JSON lines, preserves bad lines and identifies Ollama", async () => {
    const bad = "not json at all";
    const text = '{"model":"llama3","message":{"role":"assistant","content":"Hi"},"done":false}\n'
      + `${bad}\n`
      + '{"model":"llama3","message":{"role":"assistant","content":""},"done":true,"done_reason":"stop"}';
    await mount(text, "ndjson");

    expect(container.querySelectorAll("[data-testid='stream-event']")).toHaveLength(3);
    expect(container.querySelectorAll("[data-testid='json-view']")).toHaveLength(2);
    expect(container.querySelector("[data-testid='stream-raw']")?.textContent).toBe(bad);
    expect(container.querySelector("[data-testid='stream-protocol']")?.textContent).toBe("Ollama NDJSON");
    expect(container.querySelector("[data-testid='stream-stats']")?.textContent).toContain("line: 3");
  });

  test("an empty stream has stats and a copy control but no event nodes", async () => {
    await mount("", "sse");
    expect(container.querySelector("[data-testid='stream-view']")).not.toBeNull();
    expect(container.querySelector("[data-testid='stream-empty']")?.textContent).toContain("Empty SSE stream");
    expect(container.querySelector("[data-testid='stream-stats']")?.textContent).toContain("0 events");
    expect(container.querySelectorAll("[data-testid='stream-event']")).toHaveLength(0);
    expect(container.querySelector(".copybtn")).not.toBeNull();
  });

  test("2000 events initially render 100 DOM blocks and each click appends 100", async () => {
    const text = Array.from(
      { length: 2000 },
      (_, index) => `data: {"index":${index},"choices":[]}`,
    ).join("\n\n");

    const started = performance.now();
    await mount(text, "sse");
    const initialMilliseconds = performance.now() - started;
    expect(container.querySelectorAll("[data-testid='stream-event']")).toHaveLength(100);
    expect(container.querySelectorAll("[data-testid='json-view']")).toHaveLength(100);
    expect(container.querySelector("[data-testid='stream-stats']")?.textContent).toContain("2,000 events");

    const more = [...container.querySelectorAll("button")].find((button) => button.textContent?.includes("Show next 100 events"));
    expect(more).not.toBeUndefined();
    const expandedAt = performance.now();
    await act(async () => more!.click());
    const expansionMilliseconds = performance.now() - expandedAt;
    expect(container.querySelectorAll("[data-testid='stream-event']")).toHaveLength(200);
    expect(container.querySelectorAll("[data-testid='json-view']")).toHaveLength(200);

    console.log(`StreamView 2000 events: initial 100 rendered in ${initialMilliseconds.toFixed(1)} ms; next 100 in ${expansionMilliseconds.toFixed(1)} ms`);
  });
});
