import type { ComponentChildren } from "preact";
import type { PageData } from "../types";
import type { Fetch } from "../lib/data";
import { AdminShell } from "../components/Nav";
import { DetailBody } from "../components/DetailBody";
import { CallFiles } from "../components/CallFiles";
import { TokenBar } from "../components/TokenBar";
import { formatMs, formatNum, formatSpeed, LocalTime, statusClass } from "../lib/format";

function Field({ label, children }: { label: string; children: ComponentChildren }) {
  return <div><dt class="eyebrow">{label}</dt><dd class="tnum mt-1 font-medium text-fg">{children}</dd></div>;
}

export function DetailPage({ initial, fetchImpl }: { initial: PageData; fetchImpl?: Fetch }) {
  const detail = initial.detail;
  const callsURL = initial.calls_url || "/calls";
  if (!detail) {
    return (
      <AdminShell title={initial.title} nav="calls" usageURL={initial.usage_url} callsURL={callsURL}>
        <div class="error-card" role="alert">
          <span class="icon-[lucide--circle-alert] mt-0.5 text-lg" aria-hidden="true" />
          <div>
            <h1 class="font-semibold">Call details unavailable</h1>
            <p class="mt-1">detail data is missing. Return to Calls and choose another call.</p>
            <a class="btn btn-sm btn-primary mt-4" href={callsURL}><span class="icon-[lucide--arrow-left]" aria-hidden="true" /> Back to Calls</a>
          </div>
        </div>
      </AdminShell>
    );
  }
  const call = detail.call;
  const pageURL = window.location.pathname + window.location.search;
  const canceled = call.error.trim().toLowerCase() === "canceled";
  const statusLabel = canceled ? "canceled" : call.error ? "error" : call.http_status || "no response";
  const badgeClass = canceled ? "badge-warn" : call.error ? "badge-err" : statusClass(call.http_status);
  const backURL = detail.back_url || callsURL;
  return (
    <AdminShell title={initial.title} nav="calls" usageURL={initial.usage_url} callsURL={callsURL}>
      <nav class="mb-4 flex flex-wrap items-center gap-2 text-sm text-fg-muted" aria-label="Breadcrumb">
        <a class="btn btn-sm btn-ghost -ml-2" href={backURL}><span class="icon-[lucide--arrow-left]" aria-hidden="true" /> Calls</a>
        <span aria-hidden="true">/</span>
        <span class="mono" aria-current="page">#{call.id}</span>
      </nav>
      <section class="card mb-6" aria-label="Call overview">
        <div class="card-body">
          <div class="mb-5 flex flex-wrap items-start justify-between gap-3">
            <div><p class="eyebrow mb-2">Call detail</p><h1 class="page-title">Call <span class="mono">#{call.id}</span></h1></div>
            <span class={`badge ${badgeClass}`} aria-label="Call status" title={call.http_status ? `HTTP ${call.http_status}` : "No upstream response"}>{statusLabel}</span>
          </div>
          <dl class="grid grid-cols-1 gap-5 md:grid-cols-2 xl:grid-cols-3">
            <Field label="Model"><span class="mono">{call.model}</span></Field>
            <Field label="Time"><LocalTime value={call.created_at} /></Field>
            <Field label="Provider">{call.provider}{call.provider_model && <span class="subtle font-normal"> → {call.provider_model}</span>}</Field>
            <Field label="Response mode">{call.response_mode || "—"}</Field>
            <Field label="API key">{call.api_key_name || "—"}</Field>
            <Field label="Input tokens">{formatNum(call.input_tokens)}<span class="icon-[lucide--arrow-down] dir" aria-hidden="true" /></Field>
            <Field label="Output tokens">{formatNum(call.output_tokens)}<span class="icon-[lucide--arrow-up] dir" aria-hidden="true" /></Field>
            <Field label="TTFB (first body byte)">{formatMs(call.ttfb_ms)}</Field>
            <Field label="First token latency (stream)">{formatMs(call.first_token_ms)}</Field>
            <Field label="Output speed">{formatSpeed(call.output_speed)}</Field>
          </dl>
          <TokenBar input={call.input_tokens} cache={call.cache_tokens} output={call.output_tokens} />
          {call.error && (
            <div class={`${canceled ? "notice notice-info" : "error-card"} mt-5`} role={canceled ? "status" : "alert"}>
              <span class={`${canceled ? "icon-[lucide--circle-slash]" : "icon-[lucide--triangle-alert]"} mt-0.5 shrink-0`} aria-hidden="true" />
              <span class="break-words">{call.error}</span>
            </div>
          )}
          {call.s3_missing && <p class="notice notice-warning mt-4">s3_missing: one or more detail objects could not be written; the slim index row is intact.</p>}
        </div>
      </section>
      <DetailBody kind="request" detail={detail} pageURL={pageURL} fetchImpl={fetchImpl} />
      <DetailBody kind="response" detail={detail} pageURL={pageURL} fetchImpl={fetchImpl} />
      <CallFiles files={detail.files} />
    </AdminShell>
  );
}
