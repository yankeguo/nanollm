import { useEffect, useState } from "preact/hooks";
import type { DetailData } from "../types";
import type { Fetch } from "../lib/data";
import { fetchDetailBody } from "../lib/detail";
import { CopyButton } from "./CopyButton";

export function DetailBody({
  kind,
  detail,
  pageURL,
  fetchImpl,
}: {
  kind: "request" | "response";
  detail: DetailData;
  pageURL: string;
  fetchImpl?: Fetch;
}) {
  const [text, setText] = useState("");
  const [error, setError] = useState("");
  const [loading, setLoading] = useState(Boolean(kind === "request" ? detail.request_url : detail.response_url));
  useEffect(() => {
    let active = true;
    setError("");
    setText("");
    if (!(kind === "request" ? detail.request_url : detail.response_url)) {
      setLoading(false);
      return () => { active = false; };
    }
    setLoading(true);
    const controller = new AbortController();
    void fetchDetailBody(kind, detail, pageURL, fetchImpl, controller.signal)
      .then((result) => {
        if (active) setText(result.text);
      })
      .catch((err) => {
        if (active) setError(err instanceof Error ? err.message : `${kind} request failed`);
      })
      .finally(() => {
        if (active) setLoading(false);
      });
    return () => {
      active = false;
      controller.abort();
    };
  }, [kind, detail, pageURL, fetchImpl]);
  const title = kind === "request" ? "Request JSON" : "Response JSON";
  const icon = kind === "request" ? "icon-[lucide--arrow-up-right]" : "icon-[lucide--arrow-down-left]";
  return (
    <section class={`card${kind === "request" ? " mb-6" : ""}`} aria-label={title}><div class="card-body">
      <h2 class="mb-3 flex items-center gap-1.5 text-sm font-semibold text-zinc-300"><span class={`${icon} text-zinc-500`} /> {title}</h2>
      {loading && <p class="text-sm text-zinc-500" role="status">Loading {kind} directly from {detail.direct ? "object storage" : "nanollm proxy"}…</p>}
      {!loading && error && <p class="text-sm text-red-300" role="alert">{error}</p>}
      {!loading && !error && text && <div class="group/code relative"><pre class="codebox">{text}</pre><CopyButton text={text} /></div>}
      {!loading && !error && !text && <p class="text-sm text-zinc-500">detail unavailable</p>}
    </div></section>
  );
}
