import { deltasFor } from "./streamMerge";
import type { MergeableEvent } from "./streamMerge";

export const streamCategories = [
  { key: "thinking", label: "Thinking" },
  { key: "text", label: "Text" },
  { key: "tools", label: "Tool calls" },
  { key: "control", label: "Control" },
  { key: "other", label: "Other" },
] as const;

export type StreamCategory = typeof streamCategories[number]["key"];
export type StreamCategoryCounts = Record<StreamCategory, number>;

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

export function streamCategory(event: MergeableEvent, protocol: string): StreamCategory {
  const deltas = deltasFor(event, protocol);
  if (deltas.length > 0) {
    if (deltas[0].channel === "thinking") return "thinking";
    if (deltas[0].channel === "text") return "text";
    return "tools";
  }

  const type = event.type.toLowerCase();
  const value = isRecord(event.value) ? event.value : undefined;
  if (type.includes("tool") || type.includes("function") || (isRecord(value?.item) && value.item.type === "function_call")) return "tools";
  if (value && Array.isArray(value.choices) && isRecord(value.choices[0])) {
    const finish = value.choices[0].finish_reason;
    if (finish === "tool_calls") return "tools";
    if (finish !== undefined && finish !== null) return "control";
  }
  if (event.type === "[DONE]" || type === "message_delta" || /(?:^|[._])(?:start|stop|done|added|created|completed|failed|incomplete)$/.test(type)) return "control";
  if (value?.done === true || value?.done_reason !== undefined) return "control";
  if (protocol === "Ollama NDJSON" && isRecord(value?.message) && typeof value.message.content === "string") return "text";
  if (protocol === "Ollama NDJSON" && typeof value?.response === "string") return "text";
  return "other";
}

export function countStreamCategories(events: MergeableEvent[], protocol: string): StreamCategoryCounts {
  const counts: StreamCategoryCounts = { thinking: 0, text: 0, tools: 0, control: 0, other: 0 };
  for (const event of events) counts[streamCategory(event, protocol)]++;
  return counts;
}
