import type { DetailBodyResult, DetailData } from "../types";
import { fetchPage, type Fetch } from "./data";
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

async function fetchBodyText(url: string, detail: DetailData, fetchImpl: Fetch): Promise<Response> {
  return fetchImpl(detailBodyURL(url, detail), {
    headers: { Accept: "application/json" },
    credentials: detail.direct ? "omit" : "same-origin",
  });
}

// A direct presigned URL is refreshed through metadata exactly once after a
// 403. Request and response call this independently, so one can load while the
// other is refreshing or showing an error.
export async function fetchDetailBody(
  kind: "request" | "response",
  initial: DetailData,
  pageURL: string,
  fetchImpl: Fetch = fetch,
): Promise<DetailBodyResult> {
  let detail = initial;
  let retried = false;
  for (;;) {
    const rawURL = kind === "request" ? detail.request_url : detail.response_url;
    if (!rawURL) return { text: "", retried };
    const response = await fetchBodyText(rawURL, detail, fetchImpl);
    if (response.status === 403 && detail.direct && !retried) {
      retried = true;
      const page = await fetchPage(pageURL, fetchImpl);
      if (!page.detail) throw new Error("detail metadata is missing");
      detail = page.detail;
      continue;
    }
    if (!response.ok) throw new Error(`${kind} request failed: HTTP ${response.status}`);
    return { text: prettyJSON(await response.text()), retried };
  }
}
