import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import { CopyButton } from "./CopyButton";
import { detailPreviewLimit, formatByteSize, textPreview } from "../lib/preview";

const plainRowCharacters = 2048;
const plainRowHeight = 24;
const plainOverscan = 6;

function plainRows(text: string): string[] {
  const rows: string[] = [];
  for (const line of text.split("\n")) {
    if (!line.length) {
      rows.push("");
      continue;
    }
    for (let offset = 0; offset < line.length;) {
      let end = Math.min(line.length, offset + plainRowCharacters);
      if (end < line.length) {
        const previous = line.charCodeAt(end - 1);
        const next = line.charCodeAt(end);
        if (previous >= 0xd800 && previous <= 0xdbff && next >= 0xdc00 && next <= 0xdfff) end--;
      }
      rows.push(line.slice(offset, end));
      offset = end;
    }
  }
  return rows;
}

// Virtual rows keep layout work bounded even for a single multi-MiB line. The
// spacers preserve the full scroll range and CopyButton always receives the
// original, unsegmented body. Long rows scroll horizontally instead of forcing
// the browser to perform an unbounded word-wrap layout.
export function VirtualText({ text, complete = true, label = "Plain text body preview" }: { text: string; complete?: boolean; label?: string }) {
  const [scrollTop, setScrollTop] = useState(0);
  const viewport = useRef<HTMLDivElement>(null);
  const rows = useMemo(() => plainRows(text), [text]);
  useEffect(() => {
    setScrollTop(0);
    if (viewport.current) viewport.current.scrollTop = 0;
  }, [text]);
  const first = Math.max(0, Math.floor(scrollTop / plainRowHeight) - plainOverscan);
  const last = Math.min(rows.length, first + 28 + plainOverscan * 2);
  return (
    <div
      ref={viewport}
      class="codebox plain-virtual"
      tabIndex={0}
      role="region"
      aria-label={label}
      data-testid="plain-text-content"
      data-preview-complete={complete ? "true" : "false"}
      data-total-rows={rows.length}
      onScroll={(event) => setScrollTop(event.currentTarget.scrollTop)}
    >
      <div style={{ height: `${first * plainRowHeight}px` }} aria-hidden="true" />
      {rows.slice(first, last).map((row, index) => <div class="plain-line" data-row={first + index} key={first + index}>{row || " "}</div>)}
      <div style={{ height: `${Math.max(0, rows.length - last) * plainRowHeight}px` }} aria-hidden="true" />
    </div>
  );
}

export function PlainTextView({ text, onExpand, onCollapse, defaultExpanded = false }: { text: string; onExpand?: () => void; onCollapse?: () => void; defaultExpanded?: boolean }) {
  const [expanded, setExpanded] = useState(defaultExpanded);
  useEffect(() => {
    setExpanded(defaultExpanded);
  }, [text, defaultExpanded]);
  const preview = useMemo(() => textPreview(text), [text]);
  const truncated = preview.truncated && !expanded;
  const visible = truncated ? preview.visible : text;
  const toggle = () => {
    if (!expanded) {
      if (onExpand) onExpand();
      else setExpanded(true);
      return;
    }
    if (onCollapse) onCollapse();
    else setExpanded(false);
  };
  return (
    <div class="relative" data-testid="plain-text-view">
      <VirtualText text={visible} complete={!truncated} />
      <CopyButton text={text} />
      {preview.truncated && (
        <div class="mt-2 flex flex-wrap items-center justify-between gap-2 text-xs text-fg-muted" data-testid="preview-truncation">
          <span>{truncated ? `Showing the first ${formatByteSize(detailPreviewLimit)} of ${formatByteSize(preview.totalBytes)}. The copy button retains the complete body.` : `Showing all ${formatByteSize(preview.totalBytes)}.`}</span>
          <button type="button" class="btn btn-sm btn-outline-secondary" onClick={toggle}>
            {expanded ? "Show less" : "Show full response"}
          </button>
        </div>
      )}
    </div>
  );
}
