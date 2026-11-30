import { useEffect, useRef, useState } from "preact/hooks";

type CopyState = "idle" | "copied" | "failed";

export function CopyButton({ text, inline = false }: { text: string; inline?: boolean }) {
  const [state, setState] = useState<CopyState>("idle");
  const resetTimer = useRef<number | undefined>(undefined);
  const copied = state === "copied";
  const failed = state === "failed";
  const icon = copied ? "icon-[lucide--check]" : failed ? "icon-[lucide--circle-alert]" : "icon-[lucide--copy]";
  const announcement = copied
    ? "Copied to clipboard."
    : failed
      ? "Copy failed. Select the text and copy it manually."
      : "";

  useEffect(() => () => {
    if (resetTimer.current !== undefined) window.clearTimeout(resetTimer.current);
  }, []);

  const scheduleReset = () => {
    if (resetTimer.current !== undefined) window.clearTimeout(resetTimer.current);
    resetTimer.current = window.setTimeout(() => {
      setState("idle");
      resetTimer.current = undefined;
    }, 1600);
  };

  const copy = async () => {
    if (resetTimer.current !== undefined) window.clearTimeout(resetTimer.current);
    setState("idle");
    try {
      await navigator.clipboard.writeText(text);
      setState("copied");
    } catch {
      setState("failed");
    }
    scheduleReset();
  };

  const label = copied ? "Copied" : failed ? "Copy failed" : inline ? "Copy file reference" : "Copy";
  return (
    <>
      {inline ? (
        <button type="button" class="copy-inline" onClick={copy} title={failed ? "Copy failed; select the text and copy it manually" : "Copy reference"} aria-label={label}>
          <span class={icon} aria-hidden="true" />
          {failed && <span class="text-xs">copy failed</span>}
        </button>
      ) : (
        <button type="button" class="copybtn" onClick={copy} title={failed ? "Select the text and copy it manually" : "Copy"}>
          <span class={icon} aria-hidden="true" /> {copied ? "copied" : failed ? "copy failed" : "copy"}
        </button>
      )}
      <span class="sr-only" role="status" aria-live="polite" aria-atomic="true">{announcement}</span>
    </>
  );
}
