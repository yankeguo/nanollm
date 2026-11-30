import type { ComponentChildren } from "preact";
import type { CallRow, CallsData } from "../types";
import { callErrorClass, formatMs, formatNum, formatSpeed, LocalTime, statusClass } from "../lib/format";
import { TokenBar } from "./TokenBar";

function PageLink({ url, navigate, children, label }: { url: string; navigate: (url: string) => void; children: ComponentChildren; label?: string }) {
  const disabled = !url;
  return (
    <a
      class={`page-btn${disabled ? " page-btn-disabled" : ""}`}
      href={url || "#"}
      aria-label={label}
      aria-disabled={disabled ? "true" : undefined}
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
    <div class="my-3 flex items-center justify-center">
      <nav class="flex gap-2" aria-label="Calls pages">
        <PageLink url={calls.prev} navigate={navigate} label="Previous page"><span class="icon-[lucide--chevron-left]" /> Previous</PageLink>
        <PageLink url={calls.next} navigate={navigate} label="Next page">Next <span class="icon-[lucide--chevron-right]" /></PageLink>
      </nav>
    </div>
  );
}

function Row({ row }: { row: CallRow }) {
  const open = (event: MouseEvent) => {
    const target = event.target as Element | null;
    if (!row.has_detail || target?.closest("a,button,select,input,textarea,label")) return;
    if (event.metaKey || event.ctrlKey) window.open(row.detail_url, "_blank");
    else window.location.assign(row.detail_url);
  };
  return (
    <tr class={row.has_detail ? "cursor-pointer" : ""} onClick={open}>
      <td><LocalTime value={row.created_at} /></td>
      <td>{row.model}</td>
      <td>{row.provider}</td>
      <td>{row.response_mode}</td>
      <td>{row.api_key_name}</td>
      <td class="text-center">
        {!row.error && <span class={`badge ${statusClass(row.http_status)}`}>{row.http_status || "—"}</span>}
        {row.error && <span class={`icon-[lucide--triangle-alert] ${callErrorClass(row.http_status, row.error)}`} title={row.error} />}
      </td>
      <td class="text-right">{formatNum(row.input_tokens)}<span class="icon-[lucide--arrow-down] dir" /><TokenBar input={row.input_tokens} cache={row.cache_tokens} /></td>
      <td><span class="icon-[lucide--arrow-up] dir" />{formatNum(row.output_tokens)}</td>
      <td class="text-right">{formatMs(row.ttfb_ms)}</td>
      <td class="text-right">{formatMs(row.first_token_ms)}</td>
      <td class="text-right">{formatSpeed(row.output_speed)}</td>
      <td>
        {row.has_detail ? (
          <a class="inline-flex items-center gap-1 text-indigo-300 transition-colors hover:text-indigo-200" href={row.detail_url}>
            <span class="icon-[lucide--eye]" /> {row.s3_missing ? "s3_missing" : "view"}
          </a>
        ) : <span class="text-zinc-600">—</span>}
      </td>
    </tr>
  );
}

export function CallsTable({ calls, navigate }: { calls: CallsData; navigate: (url: string) => void }) {
  return (
    <div class="card"><div class="card-body">
      <h2 class="mb-3 text-sm font-semibold text-zinc-300">Calls</h2>
      <div class="mb-3 flex items-start gap-2 rounded-md border border-sky-500/40 bg-sky-500/10 px-3 py-2 text-sm text-sky-100" role="note">
        <span class="icon-[lucide--info] mt-0.5 shrink-0" />
        <span>Only the current filter window is shown. Navigate page by page with Previous (newer) and Next (older); total pages and numbered jumps are not available.</span>
      </div>
      <Pager calls={calls} navigate={navigate} />
      <div class="overflow-x-auto">
        <table class="tbl tbl-hover tnum">
          <thead><tr>
            <th>Time</th><th>Model</th><th>Provider</th><th>Mode</th><th>API key</th>
            <th class="text-center">Status</th><th class="text-right">In <span class="icon-[lucide--arrow-down]" /></th><th><span class="icon-[lucide--arrow-up]" /> Out</th>
            <th class="text-right">TTFB</th><th class="text-right">TTFT</th><th class="text-right">tok/s</th><th>Detail</th>
          </tr></thead>
          <tbody>
            {calls.rows.length ? calls.rows.map((row) => <Row key={row.id} row={row} />) : (
              <tr><td colSpan={12}><div class="empty"><span class="icon-[lucide--inbox] text-2xl" /> No calls in this range</div></td></tr>
            )}
          </tbody>
        </table>
      </div>
      <Pager calls={calls} navigate={navigate} />
    </div></div>
  );
}
