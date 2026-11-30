import { useCallback, useEffect, useRef, useState } from "preact/hooks";
import type { PageData } from "../types";

export type Fetch = typeof fetch;

export function readInitialData(): PageData {
  const holder = document.getElementById("nanollm-data");
  if (!holder?.textContent) throw new Error("nanollm initial data is missing");
  return JSON.parse(holder.textContent) as PageData;
}

export async function fetchPage(url: string, fetchImpl: Fetch = fetch): Promise<PageData> {
  const response = await fetchImpl(url, {
    headers: { Accept: "application/json" },
    credentials: "same-origin",
  });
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
      if (push) window.history.pushState({ nanollm: true }, "", url);
      setLoading(true);
      setError("");
      try {
        const response = await fetchImpl(url, {
          headers: { Accept: "application/json" },
          credentials: "same-origin",
          signal: controller.signal,
        });
        if (!response.ok) throw new Error(`page request failed: HTTP ${response.status}`);
        const next = (await response.json()) as PageData;
        if (current === sequence.current) setData(next);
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
