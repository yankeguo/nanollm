import type { ComponentChildren } from "preact";
import type { PageData } from "../types";
import type { Fetch } from "../lib/data";
import { AdminShell, PageError } from "../components/Nav";
import { DetailBody } from "../components/DetailBody";
import { CallFiles } from "../components/CallFiles";
import { TokenBar } from "../components/TokenBar";
import { callErrorClass, formatMs, formatNum, formatSpeed, LocalTime, statusClass } from "../lib/format";

function Field({ label, children }: { label: string; children: ComponentChildren }) {
  return <div><dt class="text-xs font-medium tracking-wider text-zinc-500 uppercase">{label}</dt><dd class="tnum mt-1 font-medium">{children}</dd></div>;
}

export function DetailPage({ initial, fetchImpl }: { initial: PageData; fetchImpl?: Fetch }) {
  const detail = initial.detail;
  if (!detail) {
    return (
      <AdminShell title={initial.title} nav="calls" usageURL={initial.usage_url} callsURL={initial.calls_url}>
        <PageError message="detail data is missing" />
      </AdminShell>
    );
  }
  const call = detail.call;
  const pageURL = window.location.pathname + window.location.search;
  return (
    <AdminShell title={initial.title} nav="calls" usageURL={initial.usage_url} callsURL={initial.calls_url}>
      <p class="mb-4"><a class="inline-flex items-center gap-1 text-sm text-indigo-300 transition-colors hover:text-indigo-200" href={detail.back_url || "/calls"}><span class="icon-[lucide--arrow-left]" /> Calls</a></p>
      <section class="card mb-6"><div class="card-body">
        <div class="mb-4 flex items-center gap-3"><h2 class="text-lg font-semibold text-white">Call #{call.id}</h2><span class={`badge ${statusClass(call.http_status)}`}>{call.http_status || "no response"}</span></div>
        <dl class="grid grid-cols-1 gap-4 md:grid-cols-2 xl:grid-cols-3">
          <Field label="Time"><LocalTime value={call.created_at} /></Field>
          <Field label="Model">{call.model}</Field>
          <Field label="Provider">{call.provider}{call.provider_model && <span class="font-normal text-zinc-500"> → {call.provider_model}</span>}</Field>
          <Field label="Response mode">{call.response_mode}</Field>
          <Field label="API key">{call.api_key_name}</Field>
          <Field label="Input tokens">{formatNum(call.input_tokens)}<span class="icon-[lucide--arrow-down] dir" /><TokenBar input={call.input_tokens} cache={call.cache_tokens} /></Field>
          <Field label="Output tokens">{formatNum(call.output_tokens)}<span class="icon-[lucide--arrow-up] dir" /></Field>
          <Field label="TTFB (first body byte)">{formatMs(call.ttfb_ms)}</Field>
          <Field label="First token latency (stream)">{formatMs(call.first_token_ms)}</Field>
          <Field label="Output speed">{formatSpeed(call.output_speed)}</Field>
        </dl>
        {call.error && <p class={`mt-4 flex items-start gap-2 rounded-lg border border-zinc-800 bg-zinc-950 p-3 text-sm break-words ${callErrorClass(call.http_status, call.error)}`}><span class="icon-[lucide--triangle-alert] mt-0.5 shrink-0" /><span>{call.error}</span></p>}
        {call.s3_missing && <p class="mt-4 rounded-lg border border-amber-900 bg-zinc-950 p-3 text-sm text-amber-300">s3_missing: one or more detail objects could not be written; the slim index row is intact.</p>}
      </div></section>
      <CallFiles files={detail.files} />
      <DetailBody kind="request" detail={detail} pageURL={pageURL} fetchImpl={fetchImpl} />
      <DetailBody kind="response" detail={detail} pageURL={pageURL} fetchImpl={fetchImpl} />
    </AdminShell>
  );
}
