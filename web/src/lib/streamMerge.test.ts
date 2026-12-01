import { describe, expect, test } from "bun:test";
import { mergeStreamEvents } from "./streamMerge";
import type { MergeableEvent } from "./streamMerge";

function event(type: string, value: unknown): MergeableEvent {
  return { type, value, validJSON: true };
}

function anthropic(index: number, kind: "thinking" | "text" | "tool", part: string): MergeableEvent {
  const delta = kind === "thinking"
    ? { type: "thinking_delta", thinking: part }
    : kind === "text" ? { type: "text_delta", text: part } : { type: "input_json_delta", partial_json: part };
  return event("content_block_delta", { type: "content_block_delta", index, delta });
}

describe("stream delta merging", () => {
  test("three channels plus control events produce exactly five blocks", () => {
    const events = [
      event("message_start", { type: "message_start" }),
      anthropic(0, "thinking", "think "),
      anthropic(0, "thinking", "more"),
      anthropic(1, "text", "hello "),
      anthropic(1, "text", "world"),
      anthropic(2, "tool", '{"arg"'),
      anthropic(2, "tool", ":true}"),
      event("message_stop", { type: "message_stop" }),
    ];
    const merged = mergeStreamEvents(events, "Anthropic messages");
    expect(merged).toHaveLength(5);
    expect(merged.filter((block) => block.kind === "delta").map((block) => block.kind === "delta" ? [block.channel, block.count, block.text] : null)).toEqual([
      ["thinking", 2, "think more"],
      ["text", 2, "hello world"],
      ["tool_args", 2, '{"arg":true}'],
    ]);
    // Negative control: bypassing mergeStreamEvents renders all 8 source
    // events and fails the five-block structural assertion above.
    expect(events).toHaveLength(8);
  });

  test("a block index change or a non-delta event closes the current run", () => {
    const events = [
      anthropic(0, "text", "a"),
      anthropic(1, "text", "b"),
      anthropic(1, "text", "c"),
      event("content_block_stop", { type: "content_block_stop", index: 1 }),
      anthropic(1, "text", "d"),
    ];
    const merged = mergeStreamEvents(events, "Anthropic messages");
    expect(merged.map((block) => block.kind)).toEqual(["delta", "delta", "event", "delta"]);
    expect(merged.filter((block) => block.kind === "delta").map((block) => block.kind === "delta" ? block.text : "")).toEqual(["a", "bc", "d"]);
  });

  test("OpenAI Responses maps text, reasoning, and function argument deltas", () => {
    const events = [
      event("response.reasoning_summary_text.delta", { type: "response.reasoning_summary_text.delta", output_index: 0, summary_index: 0, delta: "why" }),
      event("response.output_text.delta", { type: "response.output_text.delta", output_index: 1, content_index: 0, delta: "answer" }),
      event("response.function_call_arguments.delta", { type: "response.function_call_arguments.delta", output_index: 2, delta: "{}" }),
    ];
    const merged = mergeStreamEvents(events, "OpenAI responses");
    expect(merged.map((block) => block.kind === "delta" ? [block.channel, block.blockIndex, block.text] : null)).toEqual([
      ["thinking", "0:0", "why"],
      ["text", "1:0", "answer"],
      ["tool_args", "2", "{}"],
    ]);
  });

  test("OpenAI chat completions handles reasoning, content, and indexed tool calls", () => {
    const events = [
      event("data", { choices: [{ delta: { reasoning_content: "think", content: "text" } }] }),
      event("data", { choices: [{ delta: { tool_calls: [{ index: 3, function: { arguments: '{"x":' } }] } }] }),
      event("data", { choices: [{ delta: { tool_calls: [{ index: 3, function: { arguments: "1}" } }, { index: 4, function: { arguments: "[]" } }] } }] }),
    ];
    const merged = mergeStreamEvents(events, "OpenAI chat completions");
    expect(merged.map((block) => block.kind === "delta" ? [block.channel, block.blockIndex, block.text] : null)).toEqual([
      ["thinking", "0", "think"],
      ["text", "0", "text"],
      ["tool_args", "0:3", '{"x":1}'],
      ["tool_args", "0:4", "[]"],
    ]);
  });

  test("chat choices retain every choice and isolate their indexes", () => {
    const events = [
      event("data", { choices: [{ index: 0, delta: { content: "A0" } }, { index: 1, delta: { content: "B0" } }] }),
      event("data", { choices: [{ index: 0, delta: { content: "A1" } }, { index: 1, delta: { content: "B1" } }] }),
    ];
    const merged = mergeStreamEvents(events, "OpenAI chat completions");
    expect(merged.map((block) => block.kind === "delta" ? [block.blockIndex, block.text] : null)).toEqual([
      ["0", "A0"],
      ["1", "B0"],
      ["0", "A1"],
      ["1", "B1"],
    ]);
  });

  test("tool call id/name frames stay as source events instead of empty argument blocks", () => {
    const events = [
      event("data", { choices: [{ index: 0, delta: { tool_calls: [{ index: 0, id: "call-1", function: { name: "lookup", arguments: "" } }] } }] }),
      event("data", { choices: [{ index: 0, delta: { tool_calls: [{ index: 0, function: { arguments: "{}" } }] } }] }),
    ];
    const merged = mergeStreamEvents(events, "OpenAI chat completions");
    expect(merged.map((block) => block.kind)).toEqual(["event", "delta"]);
    expect(merged[0]?.kind === "event" && JSON.stringify(merged[0].event.value)).toContain("lookup");
  });

  test("invalid Responses indexes fall back to non-delta events without joining neighbors", () => {
    const events = [
      event("response.output_text.delta", { type: "response.output_text.delta", output_index: 0, content_index: 0, delta: "a" }),
      event("response.output_text.delta", { type: "response.output_text.delta", output_index: 0, content_index: { bad: true }, delta: "b" }),
      event("response.output_text.delta", { type: "response.output_text.delta", output_index: 0, content_index: 0, delta: "c" }),
      event("response.output_text.delta", { type: "response.output_text.delta", content_index: 0, delta: "d" }),
    ];
    const merged = mergeStreamEvents(events, "OpenAI responses");
    expect(merged.map((block) => block.kind)).toEqual(["delta", "event", "delta", "event"]);
    expect(merged[0]?.kind === "delta" && merged[0].text).toBe("a");
    expect(merged[2]?.kind === "delta" && merged[2].text).toBe("c");
  });

  test("unknown protocols and malformed events retain one event block per input", () => {
    const events = [event("data", { hello: "world" }), { type: "raw", validJSON: false }];
    expect(mergeStreamEvents(events, "SSE")).toHaveLength(2);
    expect(mergeStreamEvents(events, "OpenAI chat completions")).toHaveLength(2);
    expect(mergeStreamEvents(events, "SSE").every((block) => block.kind === "event")).toBe(true);
  });

  test("9000 contiguous deltas collapse linearly into three complete blocks", () => {
    const events = Array.from({ length: 9000 }, (_, position) => anthropic(Math.floor(position / 3000), "text", `part-${position};`));
    const started = performance.now();
    const merged = mergeStreamEvents(events, "Anthropic messages");
    const milliseconds = performance.now() - started;
    expect(merged).toHaveLength(3);
    expect(merged.every((block) => block.kind === "delta" && block.count === 3000)).toBe(true);
    expect(merged[0]?.kind === "delta" && merged[0].text.startsWith("part-0;part-1;")).toBe(true);
    expect(merged[2]?.kind === "delta" && merged[2].text.endsWith("part-8999;")).toBe(true);
    console.log(`mergeStreamEvents: 9000 events -> ${merged.length} blocks in ${milliseconds.toFixed(1)} ms`);
  });
});
