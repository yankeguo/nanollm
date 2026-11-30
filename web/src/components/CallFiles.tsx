import { useEffect, useRef, useState } from "preact/hooks";
import type { CallFile } from "../types";
import { CopyButton } from "./CopyButton";

function formatBytes(size: number): string {
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let value = Math.max(0, size);
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  const digits = unit > 0 ? 1 : 0;
  return `${value.toFixed(digits)} ${units[unit]}`;
}

function fileName(file: CallFile): string {
  return file.name || "attachment";
}

function Attachment({ file, onPreview }: { file: CallFile; onPreview: (file: CallFile, opener: HTMLButtonElement) => void }) {
  const name = fileName(file);
  return (
    <article class="attachment">
      {file.kind === "image" && (
        <button type="button" class="attachment-preview" onClick={(event) => onPreview(file, event.currentTarget)} aria-label={`Preview ${name}`}>
          <img src={file.url} alt={name} class="h-full w-full object-contain" loading="lazy" />
        </button>
      )}
      {file.kind === "video" && <video src={file.url} class="aspect-video w-full bg-surface-inset" controls preload="metadata" aria-label={name} />}
      {file.kind === "audio" && <div class="bg-surface-inset p-4"><audio src={file.url} class="w-full" controls preload="metadata" aria-label={name} /></div>}
      {file.kind === "file" && (
        <div class="flex aspect-video w-full items-center justify-center bg-surface-inset text-fg-subtle">
          <span class="icon-[lucide--file] text-4xl" aria-hidden="true" />
        </div>
      )}
      <div class="p-3">
        <h3 class="break-all text-sm font-medium text-fg" title={name}>{name}</h3>
        <p class="sub">{file.mime_type} · {formatBytes(file.size)}</p>
        <a href={file.url} download={name} target="_blank" rel="noopener" class="btn btn-sm btn-outline-secondary mt-3" aria-label={`Open or save ${name}`} title="Open in a new tab; use the browser save command if the object displays inline">
          <span class="icon-[lucide--external-link]" aria-hidden="true" /> Open / save
        </a>
        <div class="mt-2 break-all text-xs text-fg-subtle">
          <code class="mono">{`<file:${file.sha256}>`}</code> <CopyButton inline text={`<file:${file.sha256}>`} />
        </div>
      </div>
    </article>
  );
}

export function CallFiles({ files }: { files: CallFile[] }) {
  const [selected, setSelected] = useState<CallFile | null>(null);
  const openerRef = useRef<HTMLButtonElement | null>(null);
  const dialogRef = useRef<HTMLDivElement | null>(null);
  const closeRef = useRef<HTMLButtonElement | null>(null);

  useEffect(() => {
    if (!selected) return;
    closeRef.current?.focus();
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key === "Escape") {
        event.preventDefault();
        setSelected(null);
        return;
      }
      if (event.key !== "Tab" || !dialogRef.current) return;
      const focusable = Array.from(dialogRef.current.querySelectorAll<HTMLElement>("button:not([disabled]), a[href], [tabindex]:not([tabindex='-1'])"));
      const first = focusable[0];
      const last = focusable[focusable.length - 1];
      if (!first || !last) {
        event.preventDefault();
        return;
      }
      if (event.shiftKey && (document.activeElement === first || !dialogRef.current.contains(document.activeElement))) {
        event.preventDefault();
        last.focus();
      } else if (!event.shiftKey && document.activeElement === last) {
        event.preventDefault();
        first.focus();
      }
    };
    document.addEventListener("keydown", onKeyDown);
    return () => {
      document.removeEventListener("keydown", onKeyDown);
      const opener = openerRef.current;
      openerRef.current = null;
      if (opener?.isConnected) opener.focus();
    };
  }, [selected]);

  if (!files.length) return null;
  return (
    <section class="card mb-6" aria-label="Attachments">
      <div class="card-body">
        <h2 class="card-title mb-3"><span class="icon-[lucide--paperclip] text-fg-subtle" aria-hidden="true" /> Attachments</h2>
        <div class="grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-3">
          {files.map((file) => (
            <Attachment
              key={file.sha256}
              file={file}
              onPreview={(next, opener) => {
                openerRef.current = opener;
                setSelected(next);
              }}
            />
          ))}
        </div>
      </div>
      {selected && (
        <div
          ref={dialogRef}
          class="lightbox"
          role="dialog"
          aria-modal="true"
          aria-label={`Preview ${fileName(selected)}`}
          onClick={(event) => {
            if (event.target === event.currentTarget) setSelected(null);
          }}
        >
          <div class="relative flex max-h-full max-w-full flex-col items-center gap-3">
            <button ref={closeRef} type="button" class="icon-btn absolute top-2 right-2 z-10" onClick={() => setSelected(null)} aria-label="Close image preview">
              <span class="icon-[lucide--x]" aria-hidden="true" />
            </button>
            <img src={selected.url} alt={fileName(selected)} class="max-h-[75vh] max-w-full object-contain" />
            <a href={selected.url} download={fileName(selected)} target="_blank" rel="noopener" class="btn btn-sm btn-primary" title="Open in a new tab; use the browser save command if the object displays inline">
              <span class="icon-[lucide--external-link]" aria-hidden="true" /> Open / save {fileName(selected)}
            </a>
          </div>
        </div>
      )}
    </section>
  );
}
