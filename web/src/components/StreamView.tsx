import { Component } from "preact";
import type { ComponentChildren } from "preact";
import { useEffect, useMemo, useState } from "preact/hooks";
import { CopyButton } from "./CopyButton";
import { JsonView } from "./JsonView";
import { PlainTextView } from "./PlainTextView";

export type StreamMode = "sse" | "ndjson";

type StreamEvent = {
  raw: string;
  event?: string;
  id?: string;
  retry?: string;
  data?: string;
  structured: boolean;
};

type DisplayEvent = {
  block: StreamEvent;
  done: boolean;
  validJSON: boolean;
  value?: unknown;
  type: string;
};

type Line = {
  text: string;
  start: number;
  end: number;
  next: number;
};

const pageSize = 100;

function scanLines(text: string): Line[] {
  const lines: Line[] = [];
  let start = 0;
  let index = 0;
  while (index < text.length) {
    const char = text.charAt(index);
    if (char !== "\n" && char !== "\r") {
      index++;
      continue;
    }
    const next = index + (char === "\r" && text.charAt(index + 1) === "\n" ? 2 : 1);
    lines.push({ text: text.slice(start, index), start, end: index, next });
    start = next;
    index = next;
  }
  if (start < text.length) lines.push({ text: text.slice(start), start, end: text.length, next: text.length });
  return lines;
}

function parseSSEBlock(raw: string): StreamEvent {
  const block: StreamEvent = { raw, structured: true };
  const data: string[] = [];
  let sawField = false;

  for (const line of scanLines(raw)) {
    if (line.text.startsWith(":")) continue;
    const match = /^(event|data|id|retry)(?::(.*))?$/.exec(line.text);
    if (!match) return { raw, structured: false };
    sawField = true;
    let value = match[2] ?? "";
    if (value.startsWith(" ")) value = value.slice(1);
    switch (match[1]) {
      case "event":
        block.event = value;
        break;
      case "id":
        block.id = value;
        break;
      case "retry":
        block.retry = value;
        break;
      case "data":
        data.push(value);
        break;
    }
  }

  if (!sawField) return { raw, structured: false };
  if (data.length > 0) block.data = data.join("\n");
  return block;
}

function parseEvents(text: string, mode: StreamMode): StreamEvent[] {
  const lines = scanLines(text);
  if (mode === "ndjson") {
    return lines
      .filter((line) => line.text.trim().length > 0)
      .map((line) => ({ raw: line.text, data: line.text, structured: true }));
  }

  const events: StreamEvent[] = [];
  let blockStart = 0;
  for (const line of lines) {
    if (line.text.length !== 0) continue;
    if (line.start > blockStart) events.push(parseSSEBlock(text.slice(blockStart, line.start)));
    blockStart = line.next;
  }
  if (blockStart < text.length) events.push(parseSSEBlock(text.slice(blockStart)));
  return events;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return value !== null && typeof value === "object" && !Array.isArray(value);
}

function displayEvent(block: StreamEvent, mode: StreamMode): DisplayEvent {
  const done = mode === "sse" && block.structured && block.data === "[DONE]";
  let value: unknown;
  let validJSON = false;
  if (block.structured && block.data !== undefined && !done) {
    try {
      value = JSON.parse(block.data);
      validJSON = true;
    } catch {
      // The complete original block is rendered below instead.
    }
  }

  const dataType = validJSON && isRecord(value) && typeof value.type === "string" ? value.type : "";
  const type = block.event?.trim()
    || (done ? "[DONE]" : dataType || (mode === "ndjson" ? "line" : block.structured ? "data" : "raw"));
  return { block, done, validJSON, value, type };
}

function isAnthropicType(type: string | undefined): boolean {
  return type !== undefined && /^(?:message_(?:start|delta|stop)|content_block_(?:start|delta|stop))$/.test(type);
}

function protocolFor(events: DisplayEvent[], mode: StreamMode): string {
  for (const { block, value, validJSON } of events) {
    const dataType = validJSON && isRecord(value) && typeof value.type === "string" ? value.type : undefined;
    if (block.event?.startsWith("response.") || dataType?.startsWith("response.")) return "OpenAI responses";
    if (isAnthropicType(block.event) || isAnthropicType(dataType)) return "Anthropic messages";
  }
  for (const { value, validJSON } of events) {
    if (validJSON && isRecord(value) && Object.prototype.hasOwnProperty.call(value, "choices")) return "OpenAI chat completions";
  }
  if (mode === "ndjson") {
    for (const { value, validJSON } of events) {
      if (!validJSON || !isRecord(value)) continue;
      if (typeof value.done === "boolean" && ("message" in value || "response" in value || "model" in value || "done_reason" in value)) {
        return "Ollama NDJSON";
      }
    }
    return "NDJSON";
  }
  return "SSE";
}

function EventMetadata({ block }: { block: StreamEvent }) {
  if (block.event === undefined && block.id === undefined && block.retry === undefined) return null;
  return (
    <div class="mb-2 flex flex-wrap gap-2 text-xs text-fg-muted">
      {block.event !== undefined && <span class="badge badge-muted">event: {block.event || "(empty)"}</span>}
      {block.id !== undefined && <span class="badge badge-muted">id: {block.id || "(empty)"}</span>}
      {block.retry !== undefined && <span class="badge badge-muted">retry: {block.retry || "(empty)"}</span>}
    </div>
  );
}

function StreamEventView({ item, index }: { item: DisplayEvent; index: number }) {
  const { block, done, validJSON } = item;
  const showJSON = validJSON && block.data !== undefined;
  return (
    <section class="card" data-testid="stream-event" data-event-type={item.type} data-stream-index={index}>
      <div class="card-body p-3">
        <EventMetadata block={block} />
        {done ? (
          <span class="badge badge-warn" data-testid="stream-done">[DONE]</span>
        ) : showJSON ? (
          <JsonView text={block.data!} />
        ) : (
          <pre class="codebox plain-codebox" data-testid="stream-raw" data-stream-raw="true"><code>{block.raw}</code></pre>
        )}
      </div>
    </section>
  );
}

function StreamViewContent({ text, mode }: { text: string; mode: StreamMode }) {
  const [visibleCount, setVisibleCount] = useState(pageSize);
  useEffect(() => setVisibleCount(pageSize), [text, mode]);

  const events = useMemo(() => parseEvents(text, mode), [text, mode]);
  const visible = useMemo(
    () => events.slice(0, visibleCount).map((block) => displayEvent(block, mode)),
    [events, visibleCount, mode],
  );
  const protocol = useMemo(() => protocolFor(visible, mode), [visible, mode]);
  const stats = useMemo(() => {
    const counts = new Map<string, number>();
    for (const item of visible) counts.set(item.type, (counts.get(item.type) ?? 0) + 1);
    return [...counts.entries()];
  }, [visible]);

  return (
    <div class="group/code relative" data-testid="stream-view">
      <CopyButton text={text} />
      <div class="mb-3 flex flex-wrap items-center gap-2 pr-16 text-xs text-fg-muted" data-testid="stream-stats">
        <span class="badge badge-info" data-testid="stream-protocol">{protocol}</span>
        <span>{events.length.toLocaleString("en-US")} {mode === "sse" ? "events" : "lines"}</span>
        {stats.map(([type, count]) => <span class="badge badge-muted" key={type}>{type}: {count}</span>)}
        {visible.length < events.length && <span>Showing {visible.length} rendered blocks</span>}
      </div>

      {events.length === 0 ? (
        <div class="empty" data-testid="stream-empty">Empty {mode.toUpperCase()} stream.</div>
      ) : (
        <div class="flex flex-col gap-3">
          {visible.map((item, index) => <StreamEventView key={index} item={item} index={index} />)}
        </div>
      )}

      {visible.length < events.length && (
        <button
          type="button"
          class="btn btn-sm btn-outline-secondary mt-3"
          onClick={() => setVisibleCount((count) => Math.min(count + pageSize, events.length))}
        >
          Show next {Math.min(pageSize, events.length - visible.length)} {mode === "sse" ? "events" : "lines"}
        </button>
      )}
    </div>
  );
}

type BoundaryProps = { text: string; mode: StreamMode; children: ComponentChildren };
type BoundaryState = { failed: boolean };

class StreamErrorBoundary extends Component<BoundaryProps, BoundaryState> {
  state: BoundaryState = { failed: false };

  static getDerivedStateFromError(): BoundaryState {
    return { failed: true };
  }

  componentDidUpdate(previous: BoundaryProps) {
    if (this.state.failed && (previous.text !== this.props.text || previous.mode !== this.props.mode)) {
      this.setState({ failed: false });
    }
  }

  render() {
    if (this.state.failed) {
      return (
        <div data-testid="stream-view" data-stream-fallback="true">
          <PlainTextView text={this.props.text} />
        </div>
      );
    }
    return this.props.children;
  }
}

export function StreamView({ text, mode }: { text: string; mode: StreamMode }) {
  return (
    <StreamErrorBoundary text={text} mode={mode}>
      <StreamViewContent text={text} mode={mode} />
    </StreamErrorBoundary>
  );
}
