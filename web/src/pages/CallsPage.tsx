import type { PageData } from "../types";
import { usePageData, type Fetch } from "../lib/data";
import { AdminShell, PageError } from "../components/Nav";
import { Filters, WindowFilter, filterURL } from "../components/Filters";
import { CallsTable } from "../components/CallsTable";
import { LoadingBlock, PageHeading } from "../components/States";

export function CallsPage({ initial, fetchImpl }: { initial: PageData; fetchImpl?: Fetch }) {
  const { data, loading, error, navigate } = usePageData(initial, fetchImpl);
  const filter = data.filter;
  return (
    <AdminShell title={data.title} nav="calls" usageURL={data.usage_url} callsURL={data.calls_url}>
      <PageHeading eyebrow="Request archive" title="Call explorer" description="Inspect latency, token usage, outcomes, and archived request details. Filters and keyset cursors stay in the URL so views remain shareable." actions={filter && <WindowFilter key={filterURL(filter)} filter={filter} onNavigate={navigate} />} />
      <PageError message={error} />
      {filter && <Filters key={filterURL(filter)} filter={filter} onNavigate={navigate} />}
      <div aria-busy={loading}>
        {data.calls ? <CallsTable calls={data.calls} navigate={navigate} loading={loading} /> : loading && <LoadingBlock label="Loading calls" rows={8} />}
      </div>
    </AdminShell>
  );
}
