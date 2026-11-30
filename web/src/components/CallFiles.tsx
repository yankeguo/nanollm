import type { CallFile } from "../types";
import { formatNum } from "../lib/format";
import { CopyButton } from "./CopyButton";

function Attachment({ file }: { file: CallFile }) {
  if (file.kind === "image") return <img src={file.url} alt={file.mime_type} class="w-full rounded-lg border border-zinc-800 bg-zinc-950" loading="lazy" />;
  if (file.kind === "video") return <video src={file.url} class="w-full rounded-lg border border-zinc-800 bg-zinc-950" controls preload="metadata" />;
  if (file.kind === "audio") return <audio src={file.url} class="w-full" controls preload="metadata" />;
  return <a href={file.url} download={file.name || "attachment"} class="btn btn-sm btn-outline-secondary"><span class="icon-[lucide--download]" /> {file.mime_type} ({formatNum(file.size)} bytes)</a>;
}

export function CallFiles({ files }: { files: CallFile[] }) {
  if (!files.length) return null;
  return (
    <section class="card mb-6"><div class="card-body">
      <h2 class="mb-3 flex items-center gap-1.5 text-sm font-semibold text-zinc-300"><span class="icon-[lucide--paperclip] text-zinc-500" /> Files</h2>
      <div class="grid grid-cols-1 gap-4 md:grid-cols-2 lg:grid-cols-3">
        {files.map((file) => (
          <div key={file.sha256}>
            <Attachment file={file} />
            <div class="mt-1 text-xs break-all text-zinc-500"><code class="font-mono">{`<file:${file.sha256}>`}</code> <CopyButton inline text={`<file:${file.sha256}>`} /></div>
          </div>
        ))}
      </div>
    </div></section>
  );
}
