import { describe, expect, test } from "bun:test";
import { countStreamCategories, streamCategory } from "./streamStats";

describe("stream semantic statistics", () => {
  test("counts raw events once in five stable categories", () => {
    const events = [
      { type: "content_block_delta", validJSON: true, value: { type: "content_block_delta", index: 0, delta: { type: "thinking_delta", thinking: "why" } } },
      { type: "content_block_delta", validJSON: true, value: { type: "content_block_delta", index: 1, delta: { type: "text_delta", text: "answer" } } },
      { type: "content_block_delta", validJSON: true, value: { type: "content_block_delta", index: 2, delta: { type: "input_json_delta", partial_json: "{}" } } },
      { type: "message_stop", validJSON: true, value: { type: "message_stop" } },
      { type: "raw", validJSON: false },
    ];
    const counts = countStreamCategories(events, "Anthropic messages");
    expect(counts).toEqual({ thinking: 1, text: 1, tools: 1, control: 1, other: 1 });
    expect(Object.values(counts).reduce((sum, count) => sum + count, 0)).toBe(events.length);
  });

  test("classifies tool results, completion markers, Ollama text, and unknown events", () => {
    expect(streamCategory({ type: "response.function_call_arguments.done", validJSON: true, value: {} }, "OpenAI responses")).toBe("tools");
    expect(streamCategory({ type: "response.completed", validJSON: true, value: {} }, "OpenAI responses")).toBe("control");
    expect(streamCategory({ type: "[DONE]", validJSON: false }, "OpenAI chat completions")).toBe("control");
    expect(streamCategory({ type: "data", validJSON: true, value: { choices: [{ finish_reason: "stop", delta: {} }] } }, "OpenAI chat completions")).toBe("control");
    expect(streamCategory({ type: "data", validJSON: true, value: { choices: [{ finish_reason: "length", delta: {} }] } }, "OpenAI chat completions")).toBe("control");
    expect(streamCategory({ type: "line", validJSON: true, value: { message: { content: "hello" }, done: false } }, "Ollama NDJSON")).toBe("text");
    expect(streamCategory({ type: "line", validJSON: true, value: { done: true } }, "Ollama NDJSON")).toBe("control");
    expect(streamCategory({ type: "mystery", validJSON: true, value: {} }, "SSE")).toBe("other");
  });
});
