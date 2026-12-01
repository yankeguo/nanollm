import { useState } from "preact/hooks";
import { CopyButton } from "./CopyButton";

// Keep initial DOM work bounded for multi-megabyte streams. The complete string
// stays in state and is always what CopyButton receives; expansion is explicit.
export const plainTextPreviewLimit = 256 * 1024;

export function PlainTextView({ text }: { text: string }) {
  const [expanded, setExpanded] = useState(false);
  const truncated = text.length > plainTextPreviewLimit && !expanded;
  const visible = truncated ? text.slice(0, plainTextPreviewLimit) : text;
  return (
    <div class="group/code relative" data-testid="plain-text-view">
      <pre class="codebox"><code>{visible}</code></pre>
      <CopyButton text={text} />
      {text.length > plainTextPreviewLimit && (
        <div class="mt-2 flex flex-wrap items-center justify-between gap-2 text-xs text-fg-muted">
          <span>{truncated ? `Showing the first 256 KiB of ${text.length.toLocaleString("en-US")} characters. The copy button retains the complete body.` : `Showing all ${text.length.toLocaleString("en-US")} characters.`}</span>
          <button type="button" class="btn btn-sm btn-outline-secondary" onClick={() => setExpanded(!expanded)}>
            {expanded ? "Show less" : "Show full response"}
          </button>
        </div>
      )}
    </div>
  );
}
