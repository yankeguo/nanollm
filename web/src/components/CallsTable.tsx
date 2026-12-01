import type { ComponentChildren } from "preact";
import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import type { CallRow, CallsData } from "../types";
import { formatMs, formatNum, formatSpeed, LocalTime, statusClass } from "../lib/format";
import { TokenBar } from "./TokenBar";
import { EmptyState, Skeleton } from "./States";

function PageLink({ url, navigate, children, label }: { url: string; navigate: (url: string) => void; children: ComponentChildren; label?: string }) {
  const disabled = !url;
  return (
    <a
      class={`page-btn${disabled ? " page-btn-disabled" : ""}`}
      href={url || "#"}
      aria-label={label}
      aria-disabled={disabled ? "true" : undefined}
      tabIndex={disabled ? -1 : undefined}
      onClick={(event) => {
        if (disabled) {
          event.preventDefault();
          return;
        }
        if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        navigate(url);
      }}
    >
      {children}
    </a>
  );
}

export function Pager({ calls, navigate }: { calls: CallsData; navigate: (url: string) => void }) {
  if (!calls.prev && !calls.next) return null;
  return (
    <div class="my-4 flex justify-end">
      <nav class="flex gap-2" aria-label="Calls pages">
        <PageLink url={calls.prev} navigate={navigate} label="Previous page"><span class="icon-[lucide--chevron-left]" /> Newer</PageLink>
        <PageLink url={calls.next} navigate={navigate} label="Next page">Older <span class="icon-[lucide--chevron-right]" /></PageLink>
      </nav>
    </div>
  );
}

function openDetail(row: CallRow, event?: MouseEvent | KeyboardEvent) {
  if (!row.has_detail) return;
  if (event?.metaKey || event?.ctrlKey) window.open(row.detail_url, "_blank", "noopener");
  else window.location.assign(row.detail_url);
}

function Status({ row }: { row: CallRow }) {
  if (row.error) {
    const canceled = row.error === "canceled";
    return <span class={`badge ${canceled ? "badge-warn" : "badge-err"}`} title={row.error} aria-label={`Status: ${row.error}`}>{row.error}</span>;
  }
  return <span class={`badge ${statusClass(row.http_status)}`} aria-label={`Status: ${row.http_status || "no response"}`}>{row.http_status || "no response"}</span>;
}

function Row({ row, selected, rowRef, onFocus }: { row: CallRow; selected: boolean; rowRef: (element: HTMLTableRowElement | null) => void; onFocus: () => void }) {
  return (
    <tr
      ref={rowRef}
      class={`${row.has_detail ? "cursor-pointer" : ""}${selected ? " row-selected" : ""}`}
      tabIndex={row.has_detail ? 0 : -1}
      aria-label={row.has_detail ? `Open call ${row.id}` : undefined}
      data-call-id={row.id}
      onFocus={onFocus}
      onClick={(event) => {
        const target = event.target as Element | null;
        if (target?.closest("a,button,select,input,textarea,label")) return;
        openDetail(row, event);
      }}
      onKeyDown={(event) => {
        if (event.key === "Enter" && !(event.target as Element | null)?.closest("a,button")) {
          event.preventDefault();
          openDetail(row, event);
        }
      }}
    >
      <td>
        <LocalTime value={row.created_at} />
        <div class="mono mt-1 max-w-36 truncate text-xs text-fg-subtle" title={row.id}>#{row.id}</div>
      </td>
      <td><div class="max-w-40 truncate font-medium text-fg" title={row.model}>{row.model}</div></td>
      <td><div class="max-w-32 truncate text-fg-muted" title={row.provider}>{row.provider}</div></td>
      <td><span class="font-mono text-xs text-fg-muted">{row.response_mode || "none"}</span></td>
      <td><div class="max-w-28 truncate text-fg-muted" title={row.api_key_name}>{row.api_key_name}</div></td>
      <td class="text-center"><Status row={row} />{row.s3_missing && <span class="ml-1 inline-flex text-warning" title="Some detail objects are missing" aria-label="Some detail objects are missing"><span class="icon-[lucide--cloud-off]" /></span>}</td>
      <td class="text-right"><div class="flex justify-end"><span class="inline-flex items-center" data-testid="input-token-value">{formatNum(row.input_tokens)}<span class="icon-[lucide--arrow-down] dir" aria-hidden="true" /></span></div><TokenBar input={row.input_tokens} cache={row.cache_tokens} /></td>
      <td class="text-right"><span class="icon-[lucide--arrow-up] dir" aria-hidden="true" />{formatNum(row.output_tokens)}</td>
      <td class="text-right text-fg-muted">{formatMs(row.ttfb_ms)}</td>
      <td class="text-right text-fg-muted">{formatMs(row.first_token_ms)}</td>
      <td class="text-right text-fg-muted">{formatSpeed(row.output_speed)}</td>
      <td class="text-right">
        {row.has_detail ? (
          <a class="btn btn-sm btn-ghost" href={row.detail_url} aria-label={`View call ${row.id}`} title="View call details">
            <span class="icon-[lucide--arrow-up-right]" /><span class="sr-only">View</span>
          </a>
        ) : <span class="text-fg-subtle">—</span>}
      </td>
    </tr>
  );
}

export function CallsTable({ calls, navigate, loading = false }: { calls: CallsData; navigate: (url: string) => void; loading?: boolean }) {
  const [query, setQuery] = useState("");
  const [active, setActive] = useState(-1);
  const search = useRef<HTMLInputElement>(null);
  const rowRefs = useRef<(HTMLTableRowElement | null)[]>([]);
  const filtered = useMemo(() => {
    const needle = query.trim().toLowerCase();
    if (!needle) return calls.rows;
    return calls.rows.filter((row) => [row.id, row.model, row.provider, row.api_key_name, row.response_mode, row.error, `${row.http_status}`].some((value) => value.toLowerCase().includes(needle)));
  }, [calls.rows, query]);

  useEffect(() => {
    setActive(-1);
  }, [calls.rows, query]);

  useEffect(() => {
    const keyboard = (event: KeyboardEvent) => {
      const target = event.target;
      const editable = target instanceof Element ? target.closest("input,select,textarea,[contenteditable='true']") : null;
      if (event.key === "/" && !editable && !event.metaKey && !event.ctrlKey && !event.altKey) {
        event.preventDefault();
        search.current?.focus();
        return;
      }
      if (event.key === "Escape" && target === search.current && query) {
        event.preventDefault();
        setQuery("");
        return;
      }
      if (editable || event.metaKey || event.ctrlKey || event.altKey || (event.key !== "j" && event.key !== "k")) return;
      if (!filtered.length) return;
      event.preventDefault();
      const next = event.key === "j" ? Math.min(filtered.length - 1, active + 1) : Math.max(0, active < 0 ? 0 : active - 1);
      setActive(next);
      rowRefs.current[next]?.focus();
    };
    window.addEventListener("keydown", keyboard);
    return () => window.removeEventListener("keydown", keyboard);
  }, [active, filtered, query]);

  return (
    <section class="card" aria-label="Call records">
      <div class="card-body p-4 sm:p-5">
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div>
            <h2 class="card-title">Calls <span class="rounded-md bg-surface-raised px-2 py-0.5 text-xs font-normal text-fg-subtle">{filtered.length} on this page</span></h2>
            <p class="mt-1 text-xs text-fg-subtle">Use j / k to move, Enter to open, and / to search this page.</p>
          </div>
          <label class="relative block w-full sm:w-72">
            <span class="sr-only">Search calls on this page</span>
            <span class="icon-[lucide--search] pointer-events-none absolute top-2.5 left-3 text-fg-subtle" />
            <input ref={search} id="calls-search" class="input input-sm pl-9 pr-9" type="search" placeholder="Filter this page…" value={query} onInput={(event) => setQuery(event.currentTarget.value)} />
            <kbd class="pointer-events-none absolute top-1.5 right-2 rounded border border-edge bg-surface-raised px-1.5 py-0.5 font-mono text-[10px] text-fg-subtle">/</kbd>
          </label>
        </div>
        <div class="notice notice-info mt-4" role="note">
          <span class="icon-[lucide--info] mt-0.5 shrink-0" />
          <span>Only the current filter window is shown. Navigate page by page with Previous (newer) and Next (older); total pages and numbered jumps are not available.</span>
        </div>
        <Pager calls={calls} navigate={navigate} />
        {loading ? (
          <div class="mt-4" role="status" aria-live="polite" data-testid="loading-skeleton">
            <span class="sr-only">Loading calls</span>
            <div class="flex flex-col gap-3" aria-hidden="true">
              {Array.from({ length: 8 }, (_, index) => <Skeleton key={index} class="h-11 w-full" />)}
            </div>
          </div>
        ) : filtered.length ? (
          <div class="tbl-scroll">
            <table class="tbl tbl-hover tnum min-w-[76rem]">
              <caption class="sr-only">LLM calls in the current filter window and keyset page</caption>
              <thead><tr>
                <th scope="col">Time / ID</th><th scope="col">Model</th><th scope="col">Provider</th><th scope="col">Mode</th><th scope="col">API key</th>
                <th scope="col" class="text-center">Status</th><th scope="col" class="text-right">Input</th><th scope="col" class="text-right">Output</th>
                <th scope="col" class="text-right">TTFB</th><th scope="col" class="text-right">TTFT</th><th scope="col" class="text-right">Speed</th><th scope="col" class="text-right"><span class="sr-only">Detail</span></th>
              </tr></thead>
              <tbody>
                {filtered.map((row, index) => <Row key={row.id} row={row} selected={active === index} rowRef={(element) => { rowRefs.current[index] = element; }} onFocus={() => setActive(index)} />)}
              </tbody>
            </table>
          </div>
        ) : calls.rows.length ? (
          <div class="mt-4 border-t border-edge"><EmptyState icon="icon-[lucide--search-x]" title="No matches on this page" description="Try another model, provider, API key, status, or call ID." ><button type="button" class="btn btn-sm btn-outline-secondary" onClick={() => setQuery("")}>Clear page search</button></EmptyState></div>
        ) : (
          <div class="mt-4 border-t border-edge"><EmptyState title="No calls in this range" description="Send an OpenAI- or Anthropic-compatible request through nanollm, or widen the time range and clear dimension filters."><button type="button" class="btn btn-sm btn-outline-secondary" onClick={() => navigate("/calls")}><span class="icon-[lucide--rotate-ccw]" /> Reset filters</button></EmptyState></div>
        )}
        <Pager calls={calls} navigate={navigate} />
      </div>
    </section>
  );
}
