import type { PageData, UsageTotals } from "../types";
import { usePageData, type Fetch } from "../lib/data";
import { AdminShell, PageError } from "../components/Nav";
import { Filters, WindowFilter, filterURL } from "../components/Filters";
import { UsageCharts } from "../components/UsageCharts";
import { EmptyState, PageHeading, Skeleton } from "../components/States";
import { formatMs, formatNum } from "../lib/format";

function Stat({ label, value, icon, tone, hint }: { label: string; value: string; icon: string; tone: string; hint?: string }) {
  return (
    <section class="card" aria-label={label}>
      <div class="card-body p-4 sm:p-5">
        <div class="flex items-center justify-between gap-3">
          <span class="eyebrow">{label}</span>
          <span class={`stat-icon size-8 ${tone}`} aria-hidden="true"><span class={icon} /></span>
        </div>
        <div class="kpi-value">{value}</div>
        {hint && <p class="mt-1.5 text-xs text-fg-subtle">{hint}</p>}
      </div>
    </section>
  );
}

function Stats({ totals }: { totals: UsageTotals }) {
  const cacheRate = totals.input > 0 ? `${Math.round((totals.cache / totals.input) * 100)}% of input` : "No input in range";
  return (
    <div class="mb-6 grid grid-cols-2 gap-3 md:grid-cols-3 2xl:grid-cols-6" data-testid="usage-kpis">
      <Stat label="Calls" value={formatNum(totals.calls)} icon="icon-[lucide--activity]" tone="bg-accent-soft text-accent" hint="Requests in window" />
      <Stat label="Input" value={formatNum(totals.input)} icon="icon-[lucide--arrow-down-to-line]" tone="bg-info-soft text-info" hint="Total input tokens" />
      <Stat label="Output" value={formatNum(totals.output)} icon="icon-[lucide--arrow-up-from-line]" tone="bg-success-soft text-success" hint="Generated tokens" />
      <Stat label="Cached" value={formatNum(totals.cache)} icon="icon-[lucide--database-zap]" tone="bg-warning-soft text-warning" hint={cacheRate} />
      <Stat label="Uncached" value={formatNum(totals.uncached)} icon="icon-[lucide--database]" tone="bg-info-soft text-info" hint="Billable input tokens" />
      <Stat label="First token" value={formatMs(totals.first_token || 0)} icon="icon-[lucide--timer]" tone="bg-accent-soft text-violet" hint="Avg streaming TTFT" />
    </div>
  );
}

function UsageSkeleton() {
  return (
    <div role="status" aria-live="polite" data-testid="loading-skeleton">
      <span class="sr-only">Loading usage data</span>
      <div class="mb-6 grid grid-cols-2 gap-3 md:grid-cols-3 2xl:grid-cols-6">
        {Array.from({ length: 6 }, (_, index) => <div class="card card-body" key={index}><Skeleton class="h-3 w-20" /><Skeleton class="mt-4 h-8 w-24" /></div>)}
      </div>
      <div class="grid grid-cols-1 gap-5 lg:grid-cols-2">
        {Array.from({ length: 4 }, (_, index) => <div class="card card-body" key={index}><Skeleton class="h-5 w-40" /><Skeleton class="mt-5 h-56 w-full" /></div>)}
      </div>
    </div>
  );
}

export function UsagePage({ initial, fetchImpl }: { initial: PageData; fetchImpl?: Fetch }) {
  const { data, loading, error, navigate } = usePageData(initial, fetchImpl);
  const filter = data.filter;
  const empty = !loading && data.totals?.calls === 0;
  return (
    <AdminShell title={data.title} nav="usage" usageURL={data.usage_url} callsURL={data.calls_url}>
      <PageHeading eyebrow="Observability" title="Usage overview" description="Understand request volume, token consumption, cache efficiency, and streaming responsiveness across the selected window." actions={filter && <WindowFilter key={filterURL(filter)} filter={filter} onNavigate={navigate} />} />
      <PageError message={error} />
      {filter && <Filters key={filterURL(filter)} filter={filter} onNavigate={navigate} />}
      <div aria-busy={loading}>
        {loading ? <UsageSkeleton /> : (
          <>
            {data.totals && <Stats totals={data.totals} />}
            {empty ? (
              <div class="card"><EmptyState icon="icon-[lucide--chart-no-axes-column-increasing]" title="No usage in this window" description="Send a request through nanollm, choose a wider time range, or clear filters to see activity here." /></div>
            ) : data.chart && <UsageCharts data={data.chart} />}
          </>
        )}
      </div>
    </AdminShell>
  );
}
