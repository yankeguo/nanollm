import "../test/dom";
import { afterEach, beforeEach, describe, expect, mock, test } from "bun:test";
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
    mock.restore();
  });

  async function mount(text: string, mode: StreamMode) {
    await act(async () => render(<StreamView text={text} mode={mode} />, container));
  }

  test("SSE joins multiline data, renders metadata and marks [DONE]", async () => {
    const text = "event: content_block_delta\r\n"
      + "id: event-1\r\n"
      + "retry: 1500\r\n"
      + 'data: {"type":"content_block_delta","index":0,\r\n'
      + 'data: "delta":{"type":"text_delta","text":"你好"}}\r\n'
      + "\r\n"
      + "data: [DONE]\r\n";
    await mount(text, "sse");

    expect(container.querySelectorAll("[data-testid='stream-event']")).toHaveLength(1);
    expect(container.querySelectorAll("[data-testid='stream-delta']")).toHaveLength(1);
    expect(container.querySelector("[data-testid='stream-delta']")?.textContent).toContain("event: content_block_delta");
    expect(container.querySelector("[data-testid='stream-delta']")?.textContent).toContain("id: event-1");
    expect(container.querySelector("[data-testid='stream-delta']")?.textContent).toContain("retry: 1500");
    expect(container.querySelector("[data-testid='stream-delta']")?.textContent).toContain("你好");
    expect(container.querySelector("[data-testid='stream-done']")?.textContent).toBe("[DONE]");
    expect(container.querySelector("[data-testid='stream-protocol']")?.textContent).toBe("Anthropic messages");
    expect(container.querySelector("[data-category='text'] strong")?.textContent).toBe("1");
    expect(container.querySelector("[data-category='control'] strong")?.textContent).toBe("1");
  });

  test("full JSON events keep their original event metadata", async () => {
    await mount("event: custom\ndata: {\"type\":\"custom\",\"detail\":\"full\"}\n\n", "sse");

    const card = container.querySelector("[data-testid='stream-event']")!;
    expect(card.querySelector("[data-testid='json-view']")).not.toBeNull();
    expect(card.querySelector("[data-testid='stream-event-type']")).toBeNull();
    expect([...card.querySelectorAll(".badge")].map((badge) => badge.textContent)).toEqual(["event: custom"]);
  });

  test("OpenAI chat completions are identified from choices", async () => {
    await mount('data: {"id":"chatcmpl-1","choices":[{"delta":{"content":"Hi"}}]}\n\ndata: [DONE]\n\n', "sse");
    expect(container.querySelector("[data-testid='stream-protocol']")?.textContent).toBe("OpenAI chat completions");
    expect(container.querySelectorAll("[data-testid='stream-event']")).toHaveLength(1);
    expect(container.querySelectorAll("[data-testid='stream-delta']")).toHaveLength(1);
    expect(container.querySelector("[data-testid='stream-delta']")?.textContent).toContain("Hi");
    expect(container.querySelector("[data-category='text'] strong")?.textContent).toBe("1");
    expect(container.querySelector("[data-category='control'] strong")?.textContent).toBe("1");
  });

  test("OpenAI responses are identified from response event names", async () => {
    await mount('event: response.output_text.delta\ndata: {"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"Hi"}\n\n', "sse");
    expect(container.querySelector("[data-testid='stream-protocol']")?.textContent).toBe("OpenAI responses");
    expect(container.querySelector("[data-category='text'] strong")?.textContent).toBe("1");
    expect(container.querySelector("[data-testid='stream-delta']")?.textContent).toContain("Hi");
    expect(container.querySelector("[data-testid='stream-delta']")?.getAttribute("data-channel")).toBe("text");
  });

  test("standard JSON type drives merging even with a generic SSE event name", async () => {
    await mount('event: message\ndata: {"type":"response.output_text.delta","output_index":0,"content_index":0,"delta":"Hi"}\n\n', "sse");
    expect(container.querySelector("[data-testid='stream-protocol']")?.textContent).toBe("OpenAI responses");
    expect(container.querySelector("[data-testid='stream-delta']")?.getAttribute("data-channel")).toBe("text");
    expect(container.querySelector("[data-category='text'] strong")?.textContent).toBe("1");
  });

  test("three channels merge into exactly channel count plus non-delta events and copy stays raw", async () => {
    const source = [
      'data: {"type":"message_start"}',
      'data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"think "}}',
      'data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"more"}}',
      'data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"hello "}}',
      'data: {"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"world"}}',
      'data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\\"arg\\":"}}',
      'data: {"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"true}"}}',
      'data: {"type":"message_stop"}',
    ];
    const text = source.join("\n\n");
    const descriptor = Object.getOwnPropertyDescriptor(navigator, "clipboard");
    const writeText = mock(async (_text: string) => {});
    Object.defineProperty(navigator, "clipboard", { configurable: true, value: { writeText } });
    try {
      await mount(text, "sse");
      expect(container.querySelectorAll("[data-testid='stream-delta'], [data-testid='stream-event']")).toHaveLength(5);
      expect(container.querySelectorAll("[data-testid='stream-delta']")).toHaveLength(3);
      expect(container.querySelectorAll("[data-testid='stream-event']")).toHaveLength(2);
      expect([...container.querySelectorAll("[data-testid='stream-delta']")].map((node) => node.getAttribute("data-channel"))).toEqual(["thinking", "text", "tool_args"]);
      const categories = container.querySelector("[data-testid='stream-categories']")!;
      expect(categories.classList.contains("stream-stats-grid")).toBe(true);
      expect(categories.children).toHaveLength(5);
      expect(container.querySelector("[data-category='thinking'] strong")?.textContent).toBe("2");
      expect(container.querySelector("[data-category='text'] strong")?.textContent).toBe("2");
      expect(container.querySelector("[data-category='tools'] strong")?.textContent).toBe("2");
      expect(container.querySelector("[data-category='control'] strong")?.textContent).toBe("2");
      expect(container.querySelector("[data-category='other'] strong")?.textContent).toBe("0");
      expect(container.querySelector("[data-testid='stream-stats']")?.textContent).not.toContain("content_block_delta:");
      expect(container.querySelector("[data-testid='stream-stats']")?.textContent).toContain("B");
      expect(container.textContent).toContain("think more");
      expect(container.textContent).toContain("hello world");
      expect(container.textContent).toContain('{"arg":true}');
      // Negative control: disabling merging produces eight cards and fails the
      // exact five-block assertion.
      await act(async () => container.querySelector<HTMLButtonElement>("button.copybtn")!.click());
      expect(writeText).toHaveBeenCalledWith(text);
    } finally {
      if (descriptor) Object.defineProperty(navigator, "clipboard", descriptor);
    }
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
    expect(container.querySelector("[data-category='text'] strong")?.textContent).toBe("1");
    expect(container.querySelector("[data-category='control'] strong")?.textContent).toBe("1");
    expect(container.querySelector("[data-category='other'] strong")?.textContent).toBe("1");
  });

  test("an empty stream has stats and a copy control but no event nodes", async () => {
    await mount("", "sse");
    expect(container.querySelector("[data-testid='stream-view']")).not.toBeNull();
    expect(container.querySelector("[data-testid='stream-empty']")?.textContent).toContain("Empty SSE stream");
    expect(container.querySelector("[data-testid='stream-stats']")?.textContent).toContain("0 events");
    expect(container.querySelectorAll("[data-testid='stream-event']")).toHaveLength(0);
    expect(container.querySelector(".copybtn")).not.toBeNull();
  });

  test("3000 real delta events render as three channel blocks plus controls", async () => {
    const source = ['data: {"type":"message_start"}'];
    for (let index = 0; index < 3000; index++) {
      const channel = Math.floor(index / 1000);
      const delta = channel === 0
        ? { type: "thinking_delta", thinking: `thought-${index};` }
        : channel === 1 ? { type: "text_delta", text: `text-${index};` } : { type: "input_json_delta", partial_json: `arg-${index};` };
      source.push(`data: ${JSON.stringify({ type: "content_block_delta", index: channel, delta })}`);
    }
    source.push('data: {"type":"message_stop"}');
    const started = performance.now();
    await mount(source.join("\n\n"), "sse");
    const milliseconds = performance.now() - started;
    expect(container.querySelectorAll("[data-testid='stream-delta']")).toHaveLength(3);
    expect(container.querySelectorAll("[data-testid='stream-event']")).toHaveLength(2);
    expect(container.querySelector("[data-channel='thinking']")?.getAttribute("data-delta-count")).toBe("1000");
    expect(container.querySelector("[data-channel='text']")?.getAttribute("data-delta-count")).toBe("1000");
    expect(container.querySelector("[data-channel='tool_args']")?.getAttribute("data-delta-count")).toBe("1000");
    console.log(`StreamView merge: 3002 events -> 5 rendered blocks in ${milliseconds.toFixed(1)} ms`);
  });

  test("2000 non-delta events paginate as compact blocks without JSON cards", async () => {
    const text = Array.from(
      { length: 2000 },
      (_, index) => `data: ${JSON.stringify({
        type: "response.created",
        sequence_number: index,
        response: { id: `resp_${index}`, output: [{ type: "message", content: [{ type: "output_text", text: "x".repeat(400) }] }] },
      })}`,
    ).join("\n\n");

    const started = performance.now();
    await mount(text, "sse");
    const initialMilliseconds = performance.now() - started;
    expect(container.querySelectorAll("[data-testid='stream-event']")).toHaveLength(100);
    expect(container.querySelectorAll("[data-testid='json-view']")).toHaveLength(0);
    expect(container.querySelector("[data-testid='stream-stats']")?.textContent).toContain("2,000 events");
    const initialDOMNodes = container.querySelectorAll("*").length;

    const more = [...container.querySelectorAll("button")].find((button) => button.textContent?.includes("Show next 100 blocks"));
    expect(more).not.toBeUndefined();
    const expandedAt = performance.now();
    await act(async () => more!.click());
    const expansionMilliseconds = performance.now() - expandedAt;
    expect(container.querySelectorAll("[data-testid='stream-event']")).toHaveLength(200);
    expect(container.querySelectorAll("[data-testid='json-view']")).toHaveLength(0);
    const expandedDOMNodes = container.querySelectorAll("*").length;

    console.log(`StreamView 2000 control events: initial 100 rendered in ${initialMilliseconds.toFixed(1)} ms (${initialDOMNodes} DOM nodes); next 100 in ${expansionMilliseconds.toFixed(1)} ms (${expandedDOMNodes} DOM nodes)`);
  });
});
