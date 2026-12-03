import { Component } from "preact";
import type { ComponentChildren } from "preact";
import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from "preact/hooks";
import { CopyButton } from "./CopyButton";
import { JsonView } from "./JsonView";
import { PlainTextView, VirtualText } from "./PlainTextView";
import { isRecord, mergeStreamEvents, supportsDeltaMerge } from "../lib/streamMerge";
import type { DeltaBlock } from "../lib/streamMerge";
import { countStreamCategories, streamCategories } from "../lib/streamStats";
import { formatByteSize, textByteLength } from "../lib/preview";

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
  const type = dataType || block.event?.trim()
    || (done ? "[DONE]" : (mode === "ndjson" ? "line" : block.structured ? "data" : "raw"));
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

function EventMetadata({ block, compact = false }: { block: Pick<StreamEvent, "event" | "id" | "retry">; compact?: boolean }) {
  if (block.event === undefined && block.id === undefined && block.retry === undefined) return null;
  return (
    <div class={`${compact ? "" : "mb-2 "}flex flex-wrap gap-2 text-xs text-fg-muted`}>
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

function MergedDeltaView({ item }: { item: DeltaBlock }) {
  const label = item.channel === "tool_args" ? "tool args" : item.channel;
  return (
    <section
      class="card"
      data-testid="stream-delta"
      data-channel={item.channel}
      data-block-index={item.blockIndex}
      data-delta-count={item.count}
      data-stream-index={item.firstIndex}
    >
      <div class="card-body p-3">
        {item.source && <EventMetadata block={item.source} />}
        <div class="mb-2 flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-fg-muted">
          <span class={`badge ${item.channel === "thinking" ? "badge-info" : item.channel === "text" ? "badge-ok" : "badge-warn"}`}>{label}</span>
          <strong class="font-medium text-fg">{item.count.toLocaleString("en-US")} deltas</strong>
          <span aria-hidden="true">·</span>
          <span>{item.characters.toLocaleString("en-US")} chars</span>
          <span class="min-w-0 break-all text-fg-subtle">block {item.blockIndex} · events {item.firstIndex + 1}–{item.lastIndex + 1}</span>
        </div>
        <VirtualText text={item.text} label={`Merged ${label} deltas`} />
      </div>
    </section>
  );
}

const collapsedEventDataHeight = 48;
const compactResizeHandlers = new WeakMap<Element, () => void>();
let compactResizeObserver: ResizeObserver | undefined;

function likelyLongEventData(text: string): boolean {
  return text.length > 160 || text.split("\n").length > 3;
}

function CompactEventView({ item, index }: { item: DisplayEvent; index: number }) {
  const data = item.block.data ?? item.block.raw;
  const compactTitle = useMemo(() => {
    const raw = data.length > 512 ? data.slice(0, 512) : data;
    const flat = raw.replace(/\s+/g, " ").trim();
    return flat.length > 240 || data.length > 512 ? `${flat.slice(0, 240)}…` : flat;
  }, [data]);
  const dataID = useId();
  const dataRef = useRef<HTMLElement>(null);
  const [expanded, setExpanded] = useState(false);
  const [collapsible, setCollapsible] = useState(() => likelyLongEventData(data));

  useLayoutEffect(() => {
    setExpanded(false);
    setCollapsible(likelyLongEventData(data));
    const node = dataRef.current;
    if (!node) return;

    const measure = () => {
      // happy-dom has no layout; retain the content-based initial estimate there.
      if (node.scrollHeight > 0) setCollapsible(node.scrollHeight > collapsedEventDataHeight + 1);
    };
    measure();

    if (typeof ResizeObserver === "undefined") {
      window.addEventListener("resize", measure);
      return () => window.removeEventListener("resize", measure);
    }
    if (!compactResizeObserver) {
      compactResizeObserver = new ResizeObserver((entries) => {
        for (const entry of entries) compactResizeHandlers.get(entry.target)?.();
      });
    }
    compactResizeHandlers.set(node, measure);
    compactResizeObserver.observe(node);
    return () => {
      compactResizeObserver?.unobserve(node);
      compactResizeHandlers.delete(node);
    };
  }, [data]);

  const collapsed = collapsible && !expanded;
  const metadata = item.block.event === item.type ? { ...item.block, event: undefined } : item.block;
  return (
    <section class="card" data-testid="stream-event" data-event-type={item.type} data-stream-index={index}>
      <div class="min-w-0 px-3 py-2 text-xs">
        <div class="flex min-w-0 flex-wrap items-center gap-2" data-testid="stream-event-header">
          <span class={`badge shrink-0 ${item.done ? "badge-warn" : "badge-muted"}`} data-testid={item.done ? "stream-done" : "stream-event-type"}>{item.type}</span>
          <EventMetadata block={metadata} compact />
        </div>
        <div class={`relative mt-1.5 min-w-0 ${collapsed ? "stream-event-data-gradient" : ""}`}>
          <code
            ref={dataRef}
            id={dataID}
            class={`block min-w-0 whitespace-pre-wrap break-words font-mono leading-4 text-fg-muted ${collapsed ? "overflow-hidden" : "overflow-visible"}`}
            style={{ maxHeight: expanded ? "none" : `${collapsedEventDataHeight}px` }}
            title={compactTitle}
            data-testid="stream-event-data"
            data-collapsed={collapsed ? "true" : "false"}
          >{data || "(empty event)"}</code>
        </div>
        {collapsible && (
          <button
            type="button"
            class="mt-1 inline-flex cursor-pointer items-center p-0 font-medium text-accent hover:text-accent-hover"
            aria-expanded={expanded}
            aria-controls={dataID}
            data-testid="stream-event-toggle"
            onClick={() => setExpanded((value) => !value)}
          >{expanded ? "Collapse" : "Expand"}</button>
        )}
      </div>
    </section>
  );
}

function StreamViewContent({ text, mode }: { text: string; mode: StreamMode }) {
  const [visibleCount, setVisibleCount] = useState(pageSize);
  useEffect(() => setVisibleCount(pageSize), [text, mode]);

  const events = useMemo(() => parseEvents(text, mode), [text, mode]);
  const displayed = useMemo(() => events.map((block) => displayEvent(block, mode)), [events, mode]);
  const protocol = useMemo(() => protocolFor(displayed, mode), [displayed, mode]);
  const merged = useMemo(() => mergeStreamEvents(displayed, protocol), [displayed, protocol]);
  const visible = useMemo(() => merged.slice(0, visibleCount), [merged, visibleCount]);
  const stats = useMemo(() => countStreamCategories(displayed, protocol), [displayed, protocol]);
  const bytes = useMemo(() => textByteLength(text), [text]);

  return (
    <div class="relative" data-testid="stream-view">
      <CopyButton text={text} />
      <div class="stream-stats" data-testid="stream-stats">
        <div class="stream-stats-summary">
          <span class="badge badge-info" data-testid="stream-protocol">{protocol}</span>
          <span><strong class="font-semibold text-fg">{events.length.toLocaleString("en-US")}</strong> {mode === "sse" ? "events" : "lines"}</span>
          <span>{formatByteSize(bytes)}</span>
          <span>{merged.length.toLocaleString("en-US")} display blocks</span>
        </div>
        <div class="stream-stats-grid" data-testid="stream-categories" aria-label="Stream event categories">
          {streamCategories.map(({ key, label }) => (
            <div class={`stream-stat-chip stream-stat-${key}`} data-category={key} key={key}>
              <span>{label}</span>
              <strong>{stats[key].toLocaleString("en-US")}</strong>
            </div>
          ))}
        </div>
        {visible.length < merged.length && <div class="mt-2 text-fg-subtle">Showing {visible.length} of {merged.length} display blocks</div>}
      </div>

      {events.length === 0 ? (
        <div class="empty" data-testid="stream-empty">Empty {mode.toUpperCase()} stream.</div>
      ) : (
        <div class="flex flex-col gap-2">
          {visible.map((item) => item.kind === "delta"
            ? <MergedDeltaView item={item} key={`delta-${item.firstIndex}`} />
            : supportsDeltaMerge(protocol) && (item.event.validJSON || item.event.done)
              ? <CompactEventView item={item.event} index={item.index} key={`event-${item.index}`} />
              : <StreamEventView item={item.event} index={item.index} key={`event-${item.index}`} />)}
        </div>
      )}

      {visible.length < merged.length && (
        <button
          type="button"
          class="btn btn-sm btn-outline-secondary mt-3"
          onClick={() => setVisibleCount((count) => Math.min(count + pageSize, merged.length))}
        >
          Show next {Math.min(pageSize, merged.length - visible.length)} blocks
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
