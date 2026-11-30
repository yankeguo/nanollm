import type { PageData } from "../types";
import { usePageData, type Fetch } from "../lib/data";
import { AdminShell, PageError } from "../components/Nav";
import { Filters, filterURL } from "../components/Filters";
import { CallsTable } from "../components/CallsTable";

export function CallsPage({ initial, fetchImpl }: { initial: PageData; fetchImpl?: Fetch }) {
  const { data, loading, error, navigate } = usePageData(initial, fetchImpl);
  const filter = data.filter;
  return (
    <AdminShell title={data.title} nav="calls" usageURL={data.usage_url} callsURL={data.calls_url}>
      <PageError message={error} />
      {filter && <Filters key={filterURL(filter)} filter={filter} onNavigate={navigate} />}
      <div aria-busy={loading} class={loading ? "opacity-60 transition-opacity" : "transition-opacity"}>
        {data.calls && <CallsTable calls={data.calls} navigate={navigate} />}
      </div>
    </AdminShell>
  );
}
