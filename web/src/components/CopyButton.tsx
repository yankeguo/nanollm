import { useState } from "preact/hooks";

export function CopyButton({ text, inline = false }: { text: string; inline?: boolean }) {
  const [copied, setCopied] = useState(false);
  const icon = copied ? "icon-[lucide--check]" : "icon-[lucide--copy]";
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(text);
      setCopied(true);
      window.setTimeout(() => setCopied(false), 1200);
    } catch {
      // Clipboard permission is optional; leave the source selectable.
    }
  };
  if (inline) {
    return (
      <button type="button" class="copy-inline" onClick={copy} title="Copy reference" aria-label="Copy file reference">
        <span class={icon} />
      </button>
    );
  }
  return (
    <button type="button" class="copybtn" onClick={copy}>
      <span class={icon} /> {copied ? "copied" : "copy"}
    </button>
  );
}
