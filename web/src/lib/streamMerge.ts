export type DeltaChannel = "thinking" | "text" | "tool_args";

export type DeltaSourceMetadata = {
  event?: string;
  id?: string;
  retry?: string;
};

export type MergeableEvent = {
  type: string;
  value?: unknown;
  validJSON: boolean;
  block?: DeltaSourceMetadata;
};

export type DeltaBlock = {
  kind: "delta";
  channel: DeltaChannel;
  blockIndex: string;
  count: number;
  characters: number;
  text: string;
  firstIndex: number;
  lastIndex: number;
  source?: DeltaSourceMetadata;
};

export type EventBlock<T> = {
  kind: "event";
  event: T;
  index: number;
};

export type MergedBlock<T> = DeltaBlock | EventBlock<T>;

type Delta = {
  channel: DeltaChannel;
  blockIndex: string;
  text: string;
};

type OpenDeltaBlock = {
  channel: DeltaChannel;
  blockIndex: string;
  count: number;
  characters: number;
  parts: string[];
  firstIndex: number;
  lastIndex: number;
  source?: DeltaSourceMetadata;
};

export function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function text(value: unknown): string | null {
  return typeof value === "string" ? value : null;
}

function index(value: unknown, fallback = "0"): string | null {
  if (value === undefined) return fallback;
  return typeof value === "string" || typeof value === "number" ? String(value) : null;
}

function responsesIndex(value: Record<string, unknown>, second: "content_index" | "summary_index"): string | null {
  const output = index(value.output_index ?? value.item_id, "");
  if (output === null || output === "") return null;
  const nested = value[second];
  if (nested === undefined) return output;
  const nestedIndex = index(nested, "");
  return nestedIndex === null || nestedIndex === "" ? null : `${output}:${nestedIndex}`;
}

function responsesDeltas(value: Record<string, unknown>, type: string): Delta[] {
  const delta = text(value.delta);
  if (delta === null) return [];
  if (type === "response.output_text.delta") {
    const blockIndex = responsesIndex(value, "content_index");
    return blockIndex === null ? [] : [{ channel: "text", blockIndex, text: delta }];
  }
  if (type === "response.reasoning_summary_text.delta" || type === "response.reasoning_text.delta") {
    const blockIndex = responsesIndex(value, type === "response.reasoning_summary_text.delta" ? "summary_index" : "content_index");
    return blockIndex === null ? [] : [{ channel: "thinking", blockIndex, text: delta }];
  }
  if (type === "response.function_call_arguments.delta") {
    const blockIndex = index(value.output_index ?? value.item_id, "");
    return blockIndex === null || blockIndex === "" ? [] : [{ channel: "tool_args", blockIndex, text: delta }];
  }
  return [];
}

function anthropicDeltas(value: Record<string, unknown>, type: string): Delta[] {
  if (type !== "content_block_delta" || !isRecord(value.delta)) return [];
  const blockIndex = index(value.index, "");
  if (blockIndex === null || blockIndex === "") return [];
  const delta = value.delta;
  if (delta.type === "text_delta") {
    const part = text(delta.text);
    return part === null ? [] : [{ channel: "text", blockIndex, text: part }];
  }
  if (delta.type === "thinking_delta") {
    const part = text(delta.thinking);
    return part === null ? [] : [{ channel: "thinking", blockIndex, text: part }];
  }
  if (delta.type === "input_json_delta") {
    const part = text(delta.partial_json);
    return part === null ? [] : [{ channel: "tool_args", blockIndex, text: part }];
  }
  return [];
}

function chatDeltas(value: Record<string, unknown>): Delta[] {
  if (!Array.isArray(value.choices)) return [];
  const result: Delta[] = [];
  for (let position = 0; position < value.choices.length; position++) {
    const choice = value.choices[position];
    if (!isRecord(choice) || !isRecord(choice.delta)) continue;
    const choiceIndex = index(choice.index, String(position));
    if (choiceIndex === null) return [];
    const delta = choice.delta;
    if (Array.isArray(delta.tool_calls)) {
      for (const call of delta.tool_calls) {
        if (isRecord(call) && isRecord(call.function) && (typeof call.id === "string" || typeof call.function.name === "string")) {
          // Preserve the initial call id/name as a compact source event instead
          // of replacing it with an empty-arguments block.
          return [];
        }
      }
    }
    const thinking = text(delta.reasoning_content);
    if (thinking !== null) result.push({ channel: "thinking", blockIndex: choiceIndex, text: thinking });
    const content = text(delta.content);
    if (content !== null) result.push({ channel: "text", blockIndex: choiceIndex, text: content });
    if (Array.isArray(delta.tool_calls)) {
      for (let toolPosition = 0; toolPosition < delta.tool_calls.length; toolPosition++) {
        const call = delta.tool_calls[toolPosition];
        if (!isRecord(call) || !isRecord(call.function)) continue;
        const args = text(call.function.arguments);
        const toolIndex = index(call.index, String(toolPosition));
        if (args !== null && toolIndex !== null) result.push({ channel: "tool_args", blockIndex: `${choiceIndex}:${toolIndex}`, text: args });
      }
    }
  }
  return result;
}

export function deltasFor(event: MergeableEvent, protocol: string): Delta[] {
  if (!event.validJSON || !isRecord(event.value)) return [];
  if (protocol === "OpenAI responses") return responsesDeltas(event.value, event.type);
  if (protocol === "Anthropic messages") return anthropicDeltas(event.value, event.type);
  if (protocol === "OpenAI chat completions") return chatDeltas(event.value);
  return [];
}

export function supportsDeltaMerge(protocol: string): boolean {
  return protocol === "OpenAI responses" || protocol === "Anthropic messages" || protocol === "OpenAI chat completions";
}

/** One pass over source events; parts are joined once when each block closes. */
export function mergeStreamEvents<T extends MergeableEvent>(events: T[], protocol: string): Array<MergedBlock<T>> {
  const blocks: Array<MergedBlock<T>> = [];
  let open: OpenDeltaBlock | null = null;

  const flush = () => {
    if (!open) return;
    blocks.push({
      kind: "delta",
      channel: open.channel,
      blockIndex: open.blockIndex,
      count: open.count,
      characters: open.characters,
      text: open.parts.join(""),
      firstIndex: open.firstIndex,
      lastIndex: open.lastIndex,
      source: open.source,
    });
    open = null;
  };

  for (let eventIndex = 0; eventIndex < events.length; eventIndex++) {
    const event = events[eventIndex];
    const deltas = deltasFor(event, protocol);
    if (deltas.length === 0) {
      flush();
      blocks.push({ kind: "event", event, index: eventIndex });
      continue;
    }
    for (const delta of deltas) {
      if (open && (open.channel !== delta.channel || open.blockIndex !== delta.blockIndex)) flush();
      if (!open) {
        open = {
          channel: delta.channel,
          blockIndex: delta.blockIndex,
          count: 0,
          characters: 0,
          parts: [],
          firstIndex: eventIndex,
          lastIndex: eventIndex,
          source: event.block,
        };
      }
      open.count++;
      open.characters += delta.text.length;
      open.parts.push(delta.text);
      open.lastIndex = eventIndex;
    }
  }
  flush();
  return blocks;
}
