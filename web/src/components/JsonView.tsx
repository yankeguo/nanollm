import type { VNode } from "preact";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import { CopyButton } from "./CopyButton";
import { PlainTextView } from "./PlainTextView";
import { formatJson, jsonRowHeight, jsonRowTokens, jsonRows } from "../lib/json";
import { detailPreviewLimit, formatByteSize, textByteLength } from "../lib/preview";

const jsonOverscan = 6;

function JsonLine({ text, inString, escaped, isKey, afterKey, literal, row }: { text: string; inString: boolean; escaped: boolean; isKey: boolean; afterKey: boolean; literal?: "json-number" | "json-boolean" | "json-null"; row: number }): VNode {
  const tokens = useMemo(() => jsonRowTokens(text, inString, escaped, isKey, afterKey, literal), [text, inString, escaped, isKey, afterKey, literal]);
  return (
    <div class="json-line" data-row={row}>
      {tokens.map((token, index) => token.className
        ? <span class={token.className} key={index}>{token.text}</span>
        : token.text)}
      {text.length === 0 ? " " : null}
    </div>
  );
}

function FormattedJson({ text }: { text: string }) {
  const [scrollTop, setScrollTop] = useState(0);
  const viewport = useRef<HTMLDivElement>(null);
  const rows = useMemo(() => jsonRows(text), [text]);
  useEffect(() => {
    setScrollTop(0);
    if (viewport.current) viewport.current.scrollTop = 0;
  }, [text]);

  const first = Math.max(0, Math.floor(scrollTop / jsonRowHeight) - jsonOverscan);
  const last = Math.min(rows.length, first + 28 + jsonOverscan * 2);
  return (
    <div
      ref={viewport}
      class="codebox json-virtual"
      tabIndex={0}
      role="region"
      aria-label="Formatted JSON"
      data-testid="json-formatted"
      data-total-rows={rows.length}
      onScroll={(event) => setScrollTop(event.currentTarget.scrollTop)}
    >
      <div style={{ height: `${first * jsonRowHeight}px` }} aria-hidden="true" />
      {rows.slice(first, last).map((row, index) => <JsonLine {...row} row={first + index} key={first + index} />)}
      <div style={{ height: `${Math.max(0, rows.length - last) * jsonRowHeight}px` }} aria-hidden="true" />
    </div>
  );
}

export function JsonView({ text }: { text: string }) {
  const [showFull, setShowFull] = useState(false);
  useEffect(() => {
    setShowFull(false);
  }, [text]);
  const bytes = useMemo(() => textByteLength(text), [text]);
  const overLimit = bytes > detailPreviewLimit;
  const parsed = useMemo(() => {
    if (overLimit && !showFull) return { attempted: false, valid: false, formatted: "" };
    try {
      JSON.parse(text);
      return { attempted: true, valid: true, formatted: formatJson(text) };
    } catch {
      return { attempted: true, valid: false, formatted: "" };
    }
  }, [text, overLimit, showFull]);

  if (overLimit && !showFull) return <PlainTextView text={text} onExpand={() => setShowFull(true)} />;
  if (!parsed.valid) return <PlainTextView key={showFull ? "full" : "preview"} text={text} defaultExpanded={showFull} onCollapse={overLimit ? () => setShowFull(false) : undefined} />;

  return (
    <div class="relative" data-testid="json-view">
      <FormattedJson text={parsed.formatted} />
      <CopyButton text={text} />
      {overLimit && (
        <div class="mt-2 flex flex-wrap items-center justify-between gap-2 text-xs text-fg-muted" data-testid="preview-truncation">
          <span>Showing all {formatByteSize(bytes)} with syntax highlighting and virtual rows.</span>
          <button type="button" class="btn btn-sm btn-outline-secondary" onClick={() => setShowFull(false)}>Show less</button>
        </div>
      )}
    </div>
  );
}
