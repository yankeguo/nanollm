import type { PageData, UsageTotals } from "../types";
import { usePageData, type Fetch } from "../lib/data";
import { AdminShell, PageError } from "../components/Nav";
import { Filters, filterURL } from "../components/Filters";
import { UsageCharts } from "../components/UsageCharts";
import { TokenBar } from "../components/TokenBar";
import { formatNum } from "../lib/format";

function Stats({ totals }: { totals: UsageTotals }) {
  return (
    <div class="mb-6 grid grid-cols-2 gap-3 md:grid-cols-3">
      <div class="card"><div class="card-body flex items-center gap-3 py-3"><span class="stat-icon bg-indigo-500/15 text-indigo-300"><span class="icon-[lucide--activity]" /></span><div><div class="text-xs font-medium tracking-wider text-zinc-500 uppercase">Calls</div><div class="tnum text-2xl font-semibold text-white">{formatNum(totals.calls)}</div></div></div></div>
      <div class="card"><div class="card-body flex items-center gap-3 py-3"><span class="stat-icon bg-sky-500/15 text-sky-300"><span class="icon-[lucide--arrow-down]" /></span><div><div class="text-xs font-medium tracking-wider text-zinc-500 uppercase">Input tokens</div><div class="tnum text-2xl font-semibold text-white">{formatNum(totals.input)}</div><TokenBar input={totals.input} cache={totals.cache} /></div></div></div>
      <div class="card"><div class="card-body flex items-center gap-3 py-3"><span class="stat-icon bg-emerald-500/15 text-emerald-300"><span class="icon-[lucide--arrow-up]" /></span><div><div class="text-xs font-medium tracking-wider text-zinc-500 uppercase">Output tokens</div><div class="tnum text-2xl font-semibold text-white">{formatNum(totals.output)}</div></div></div></div>
    </div>
  );
}

export function UsagePage({ initial, fetchImpl }: { initial: PageData; fetchImpl?: Fetch }) {
  const { data, loading, error, navigate } = usePageData(initial, fetchImpl);
  const filter = data.filter;
  return (
    <AdminShell title={data.title} nav="usage" usageURL={data.usage_url} callsURL={data.calls_url}>
      <PageError message={error} />
      {filter && <Filters key={filterURL(filter)} filter={filter} onNavigate={navigate} />}
      <div aria-busy={loading} class={loading ? "opacity-60 transition-opacity" : "transition-opacity"}>
        {data.totals && <Stats totals={data.totals} />}
        {data.chart && <UsageCharts data={data.chart} />}
      </div>
    </AdminShell>
  );
}
