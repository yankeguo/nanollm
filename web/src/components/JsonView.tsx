import type { VNode } from "preact";
import { useMemo, useState } from "preact/hooks";
import { CopyButton } from "./CopyButton";
import { PlainTextView, VirtualText } from "./PlainTextView";
import { detailPreviewLimit, formatByteSize, textByteLength } from "../lib/preview";

const initialObjectEntries = 100;
const initialOpenDepth = 2;

function JsonValue({ value, depth = 0 }: { value: unknown; depth?: number }): VNode {
  const [open, setOpen] = useState(depth < initialOpenDepth);
  const [visibleEntries, setVisibleEntries] = useState(initialObjectEntries);
  if (value !== null && typeof value === "object") {
    const array = Array.isArray(value);
    const entries: Array<[string, unknown]> = array
      ? value.map((item, index) => [`${index}`, item])
      : Object.entries(value);
    const openBrace = array ? "[" : "{";
    const closeBrace = array ? "]" : "}";
    const shown = entries.slice(0, visibleEntries);
    return (
      <details class="json-node" open={open} onToggle={(event) => setOpen(event.currentTarget.open)}>
        <summary class="cursor-pointer select-none">
          <span>{openBrace}</span>
          <span class="ml-2 text-fg-subtle">… {entries.length} {array ? "items" : "keys"} {closeBrace}</span>
        </summary>
        {open && (
          <div class="ml-3 border-l border-edge pl-4">
            {shown.map(([key, item], index) => (
              <div key={key}>
                {!array && <><span class="json-key">{JSON.stringify(key)}</span><span>: </span></>}
                <JsonValue value={item} depth={depth + 1} />
                {index < shown.length - 1 ? "," : ""}
              </div>
            ))}
            {shown.length < entries.length && (
              <button type="button" class="btn btn-sm btn-outline-secondary my-2" onClick={() => setVisibleEntries((count) => count + initialObjectEntries)}>
                Show more ({shown.length} / {entries.length})
              </button>
            )}
          </div>
        )}
        <span>{closeBrace}</span>
      </details>
    );
  }
  if (typeof value === "string" && value.length > 65536) {
    return <span class="json-string json-literal-long"><VirtualText text={JSON.stringify(value)} label="Long JSON string" /></span>;
  }
  if (typeof value === "string") return <span class="json-string">{JSON.stringify(value)}</span>;
  if (typeof value === "number") return <span class="json-number">{JSON.stringify(value)}</span>;
  if (typeof value === "boolean") return <span class="json-boolean">{String(value)}</span>;
  return <span class="json-null">null</span>;
}

export function JsonView({ text }: { text: string }) {
  const [showFull, setShowFull] = useState(false);
  const bytes = useMemo(() => textByteLength(text), [text]);
  const overLimit = bytes > detailPreviewLimit;
  const parsed = useMemo(() => {
    if (overLimit && !showFull) return { attempted: false, valid: false, value: null as unknown };
    try {
      return { attempted: true, valid: true, value: JSON.parse(text) as unknown };
    } catch {
      return { attempted: true, valid: false, value: null as unknown };
    }
  }, [text, overLimit, showFull]);

  if (overLimit && !showFull) return <PlainTextView text={text} onExpand={() => setShowFull(true)} />;
  if (!parsed.valid) return <PlainTextView text={text} defaultExpanded={showFull} />;

  return (
    <div class="group/code relative" data-testid="json-view">
      <pre class="codebox"><code><JsonValue value={parsed.value} /></code></pre>
      <CopyButton text={text} />
      {overLimit && (
        <div class="mt-2 flex flex-wrap items-center justify-between gap-2 text-xs text-fg-muted" data-testid="preview-truncation">
          <span>Showing all {formatByteSize(bytes)} with deep objects collapsed and large collections batched.</span>
          <button type="button" class="btn btn-sm btn-outline-secondary" onClick={() => setShowFull(false)}>Show less</button>
        </div>
      )}
    </div>
  );
}
