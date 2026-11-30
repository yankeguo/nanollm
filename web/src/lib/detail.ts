import type { DetailBodyResult, DetailData } from "../types";
import { assertAdminResponse, fetchPage, type Fetch } from "./data";
import { prettyJSON } from "./format";

export function detailBodyURL(rawURL: string, detail: DetailData): string {
  if (!detail.direct) return rawURL;
  const parsed = new URL(rawURL, window.location.origin);
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") throw new Error("detail URL must use HTTP(S)");
  if (detail.public_origin && parsed.origin !== new URL(detail.public_origin).origin) {
    throw new Error("detail URL does not use the configured public origin");
  }
  return parsed.toString();
}

async function fetchBodyText(url: string, detail: DetailData, fetchImpl: Fetch, signal?: AbortSignal): Promise<Response> {
  const response = await fetchImpl(detailBodyURL(url, detail), {
    headers: { Accept: "application/json" },
    credentials: detail.direct ? "omit" : "same-origin",
    signal,
  });
  // A 401/redirect from object storage is an object-storage failure, not an
  // admin session failure. Only same-origin proxy bodies use admin auth.
  if (!detail.direct) assertAdminResponse(response);
  return response;
}

const metadataRefreshes = new WeakMap<Fetch, Map<string, Promise<DetailData>>>();

function refreshDetailMetadata(pageURL: string, fetchImpl: Fetch): Promise<DetailData> {
  let byURL = metadataRefreshes.get(fetchImpl);
  if (!byURL) {
    byURL = new Map();
    metadataRefreshes.set(fetchImpl, byURL);
  }
  const existing = byURL.get(pageURL);
  if (existing) return existing;

  const pending = fetchPage(pageURL, fetchImpl).then((page) => {
    if (!page.detail) throw new Error("detail metadata is missing");
    return page.detail;
  });
  byURL.set(pageURL, pending);
  const clear = () => {
    if (byURL.get(pageURL) !== pending) return;
    byURL.delete(pageURL);
    if (byURL.size === 0) metadataRefreshes.delete(fetchImpl);
  };
  // Share only while in flight. Both fulfilled and rejected promises are
  // removed so later retries never reuse stale metadata or a cached failure.
  void pending.then(clear, clear);
  return pending;
}

function abortReason(signal: AbortSignal): unknown {
  return signal.reason ?? new DOMException("The operation was aborted", "AbortError");
}

function throwIfAborted(signal?: AbortSignal): void {
  if (signal?.aborted) throw abortReason(signal);
}

function awaitWithSignal<T>(promise: Promise<T>, signal?: AbortSignal): Promise<T> {
  if (!signal) return promise;
  throwIfAborted(signal);
  return new Promise<T>((resolve, reject) => {
    const onAbort = () => reject(abortReason(signal));
    const clear = () => signal.removeEventListener("abort", onAbort);
    signal.addEventListener("abort", onAbort, { once: true });
    promise.then(
      (value) => {
        clear();
        resolve(value);
      },
      (error) => {
        clear();
        reject(error);
      },
    );
  });
}

// Each body retries a direct presigned URL exactly once after a 403. Concurrent
// request/response refreshes share one in-flight metadata request.
export async function fetchDetailBody(
  kind: "request" | "response",
  initial: DetailData,
  pageURL: string,
  fetchImpl: Fetch = fetch,
  signal?: AbortSignal,
): Promise<DetailBodyResult> {
  let detail = initial;
  let retried = false;
  for (;;) {
    throwIfAborted(signal);
    const rawURL = kind === "request" ? detail.request_url : detail.response_url;
    if (!rawURL) return { text: "", retried };
    const response = await fetchBodyText(rawURL, detail, fetchImpl, signal);
    throwIfAborted(signal);
    if (response.status === 403 && detail.direct && !retried) {
      retried = true;
      detail = await awaitWithSignal(refreshDetailMetadata(pageURL, fetchImpl), signal);
      continue;
    }
    if (!response.ok) throw new Error(`${kind} request failed: HTTP ${response.status}`);
    return { text: prettyJSON(await response.text()), retried };
  }
}
