import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import type { PageData } from "../types";

export type Fetch = typeof fetch;

export function readInitialData(): PageData {
  const holder = document.getElementById("nanollm-data");
  if (!holder?.textContent) throw new Error("nanollm initial data is missing");
  return JSON.parse(holder.textContent) as PageData;
}

export function assertAdminResponse(response: Response): void {
  let loginRedirect = false;
  if (response.redirected) {
    try {
      loginRedirect = new URL(response.url, window.location.origin).pathname === "/login";
    } catch {
      // A malformed response URL is handled by the normal HTTP/JSON checks.
    }
  }
  if (response.status !== 401 && !loginRedirect) return;
  window.location.assign("/login");
  throw new Error("admin session expired");
}

export async function fetchPage(url: string, fetchImpl: Fetch = fetch, signal?: AbortSignal): Promise<PageData> {
  const response = await fetchImpl(url, {
    headers: { Accept: "application/json" },
    credentials: "same-origin",
    signal,
  });
  assertAdminResponse(response);
  if (!response.ok) throw new Error(`page request failed: HTTP ${response.status}`);
  return (await response.json()) as PageData;
}

export function usePageData(initial: PageData, fetchImpl: Fetch = fetch) {
  const [data, setData] = useState(initial);
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState("");
  const abortRef = useRef<AbortController | null>(null);
  const sequence = useRef(0);

  const load = useCallback(
    async (url: string, push: boolean) => {
      abortRef.current?.abort();
      const controller = new AbortController();
      abortRef.current = controller;
      const current = ++sequence.current;
      setLoading(true);
      setError("");
      try {
        const next = await fetchPage(url, fetchImpl, controller.signal);
        if (current === sequence.current) {
          if (push) window.history.pushState({ nanollm: true }, "", url);
          setData(next);
        }
      } catch (err) {
        if (current === sequence.current && !controller.signal.aborted) {
          setError(err instanceof Error ? err.message : "page request failed");
        }
      } finally {
        if (current === sequence.current) setLoading(false);
      }
    },
    [fetchImpl],
  );

  useEffect(() => {
    const onPopState = () => void load(window.location.pathname + window.location.search, false);
    window.addEventListener("popstate", onPopState);
    return () => {
      window.removeEventListener("popstate", onPopState);
      abortRef.current?.abort();
    };
  }, [load]);

  const navigate = useCallback((url: string) => void load(url, true), [load]);
  return { data, loading, error, navigate };
}
