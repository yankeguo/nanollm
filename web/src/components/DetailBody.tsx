import { useEffect, useState } from "preact/hooks";
import type { DetailData } from "../types";
import type { Fetch } from "../lib/data";
import { fetchDetailBody } from "../lib/detail";
import { JsonView } from "./JsonView";
import { PlainTextView } from "./PlainTextView";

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
  const streaming = kind === "response" && (detail.call.response_mode === "sse" || detail.call.response_mode === "ndjson");
  const title = kind === "request" ? "Request JSON" : streaming ? `Response ${detail.call.response_mode.toUpperCase()} stream` : "Response JSON";
  const icon = kind === "request" ? "icon-[lucide--arrow-up-right]" : "icon-[lucide--arrow-down-left]";
  return (
    <section class="card mb-6" aria-label={title}>
      <div class="card-body" aria-busy={loading}>
        <h2 class="card-title mb-3"><span class={`${icon} text-fg-subtle`} aria-hidden="true" /> {title}</h2>
        {loading && (
          <div role="status" aria-live="polite">
            <span class="sr-only">Loading {kind} directly from {detail.direct ? "object storage" : "nanollm proxy"}…</span>
            <div class="flex flex-col gap-3" aria-hidden="true">
              <div class="skeleton h-4 w-2/5" />
              <div class="skeleton h-4 w-full" />
              <div class="skeleton h-4 w-4/5" />
            </div>
          </div>
        )}
        {!loading && error && (
          <div class="error-card" role="alert">
            <span class="icon-[lucide--circle-alert] mt-0.5 text-lg" aria-hidden="true" />
            <div><h3 class="font-semibold">Unable to load {kind}</h3><p class="mt-1 break-words">{error}</p></div>
          </div>
        )}
        {!loading && !error && text && (kind === "request" || !streaming ? <JsonView text={text} /> : <PlainTextView text={text} />)}
        {!loading && !error && !text && (
          <div class="empty">
            <span class="empty-icon" aria-hidden="true"><span class="icon-[lucide--file-x]" /></span>
            <p>No {kind} body is available for this call.</p>
          </div>
        )}
      </div>
    </section>
  );
}
