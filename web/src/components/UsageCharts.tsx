import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import Chart, { type ChartConfiguration } from "chart.js/auto";
import type { UsageChart } from "../types";

const tick = { color: "#71717a" };
const grid = { color: "#27272a" };
const tooltip = {
  backgroundColor: "#18181b",
  borderColor: "#3f3f46",
  borderWidth: 1,
  titleColor: "#e4e4e7",
  bodyColor: "#a1a1aa",
  padding: 10,
  cornerRadius: 8,
  displayColors: true,
  boxPadding: 4,
};
const legend = { labels: { usePointStyle: true, pointStyle: "circle", boxWidth: 6, boxHeight: 6, padding: 16 } };
Chart.defaults.color = "#71717a";
Chart.defaults.borderColor = "#27272a";

type ChartConfigFactory = (element: HTMLCanvasElement) => ChartConfiguration;

function ChartPanel({
  title,
  description,
  icon,
  emptyText,
  hasData,
  config,
}: {
  title: string;
  description?: string;
  icon: string;
  emptyText: string;
  hasData: boolean;
  config: ChartConfigFactory;
}) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const [empty, setEmpty] = useState(!hasData);
  useEffect(() => {
    setEmpty(!hasData);
    if (!hasData || !canvas.current) return;
    const chart = new Chart(canvas.current, config(canvas.current));
    return () => chart.destroy();
  }, [hasData, config]);
  return (
    <div class="card"><div class="card-body">
      <h2 class={`${description ? "mb-1" : "mb-3"} flex items-center gap-1.5 text-sm font-semibold text-zinc-300`}><span class={`${icon} text-zinc-500`} /> {title}</h2>
      {description && <p class="mb-3 text-xs text-zinc-500">{description}</p>}
      <div class={`relative h-64${empty ? " hidden" : ""}`}><canvas ref={canvas} /></div>
      {empty && <div class="empty"><span class="icon-[lucide--chart-no-axes-column] text-2xl" /> {emptyText}</div>}
    </div></div>
  );
}

const scales = (stacked = false) => ({
  x: { ticks: tick, grid: { display: false }, stacked },
  y: { ticks: tick, grid, beginAtZero: true, stacked },
});
const line = (label: string, data: (number | null)[], color: string, backgroundColor: string) => ({
  label,
  data,
  borderColor: color,
  backgroundColor,
  tension: 0.3,
  fill: true,
  pointRadius: 2,
  pointBackgroundColor: color,
});
const gaps = (series: number[]) => series.map((value) => (value > 0 ? value : null));
const any = (series: number[]) => series.some((value) => value > 0);

export function UsageCharts({ data }: { data: UsageChart }) {
  const labels = data.labels || [];
  const tokensConfig = useMemo<ChartConfigFactory>(() => {
    const uncached = labels.map((_, index) => Math.max(0, (data.input[index] || 0) - (data.cache[index] || 0)));
    return () => ({
      type: "bar",
      data: { labels, datasets: [
        { label: "uncached input", data: uncached, backgroundColor: "#7dd3fc", stack: "input", borderRadius: 3, maxBarThickness: 28 },
        { label: "cached input", data: data.cache, backgroundColor: "#fcd34d", stack: "input", borderRadius: 3, maxBarThickness: 28 },
        { label: "output", data: data.output, backgroundColor: "#6ee7b7", stack: "output", borderRadius: 3, maxBarThickness: 28 },
      ] },
      options: { responsive: true, maintainAspectRatio: false, plugins: { legend, tooltip }, scales: scales(true) },
    });
  }, [data]);
  const callsConfig = useMemo<ChartConfigFactory>(() => () => ({
    type: "line",
    data: { labels, datasets: [line("calls", data.calls, "#818cf8", "rgb(129 140 248 / 0.12)")] },
    options: { responsive: true, maintainAspectRatio: false, plugins: { legend, tooltip }, scales: scales() },
  }), [data]);
  const latencyConfig = useMemo<ChartConfigFactory>(() => () => ({
    type: "line",
    data: { labels, datasets: [line("avg streaming first token latency (ms)", gaps(data.first_token), "#f0abfc", "rgb(240 171 252 / 0.12)")] },
    options: { responsive: true, maintainAspectRatio: false, plugins: { legend, tooltip }, scales: scales() },
  }), [data]);
  const speedConfig = useMemo<ChartConfigFactory>(() => () => ({
    type: "line",
    data: { labels, datasets: [line("avg streaming output speed (tok/s)", gaps(data.output_speed), "#fdba74", "rgb(253 186 116 / 0.12)")] },
    options: { responsive: true, maintainAspectRatio: false, plugins: { legend, tooltip }, scales: scales() },
  }), [data]);
  return (
    <div class="mb-6 grid grid-cols-1 gap-6 lg:grid-cols-2">
      <ChartPanel
        title="Tokens by period"
        icon="icon-[lucide--chart-column]"
        emptyText="No token data in this range"
        hasData={labels.length > 0 && (any(data.input) || any(data.output))}
        config={tokensConfig}
      />
      <ChartPanel
        title="Calls by period"
        icon="icon-[lucide--chart-line]"
        emptyText="No calls in this range"
        hasData={labels.length > 0 && any(data.calls)}
        config={callsConfig}
      />
      <ChartPanel
        title="Streaming first token latency by period"
        description="SSE/NDJSON rows with output tokens only; JSON and unclassified rows are excluded."
        icon="icon-[lucide--timer]"
        emptyText="No latency data in this range"
        hasData={labels.length > 0 && any(data.first_token)}
        config={latencyConfig}
      />
      <ChartPanel
        title="Streaming output speed by period"
        description="SSE/NDJSON copy finished without error, with a protocol terminator, no in-band error event, and ≥10ms observation window; JSON and unclassified rows are excluded."
        icon="icon-[lucide--gauge]"
        emptyText="No speed data in this range"
        hasData={labels.length > 0 && any(data.output_speed)}
        config={speedConfig}
      />
    </div>
  );
}
