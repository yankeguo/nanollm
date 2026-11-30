import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import {
  BarController,
  BarElement,
  CategoryScale,
  Chart,
  Filler,
  Legend,
  LinearScale,
  LineController,
  LineElement,
  PointElement,
  Tooltip,
  type ChartConfiguration,
} from "chart.js";
import type { UsageChart } from "../types";
import { EmptyState } from "./States";

Chart.register(BarController, BarElement, CategoryScale, Filler, Legend, LinearScale, LineController, LineElement, PointElement, Tooltip);

type ChartConfigFactory = (element: HTMLCanvasElement) => ChartConfiguration;

function cssColor(name: string, fallback: string): string {
  if (typeof document === "undefined") return fallback;
  return getComputedStyle(document.documentElement).getPropertyValue(name).trim() || fallback;
}

function useColorScheme(): boolean {
  const [dark, setDark] = useState(() => typeof window !== "undefined" && window.matchMedia?.("(prefers-color-scheme: dark)").matches);
  useEffect(() => {
    const media = window.matchMedia?.("(prefers-color-scheme: dark)");
    if (!media) return;
    const update = () => setDark(media.matches);
    media.addEventListener?.("change", update);
    return () => media.removeEventListener?.("change", update);
  }, []);
  return dark;
}

function useReducedMotion(): boolean {
  const [reduced, setReduced] = useState(() => typeof window !== "undefined" && window.matchMedia?.("(prefers-reduced-motion: reduce)").matches);
  useEffect(() => {
    const media = window.matchMedia?.("(prefers-reduced-motion: reduce)");
    if (!media) return;
    const update = () => setReduced(media.matches);
    media.addEventListener?.("change", update);
    return () => media.removeEventListener?.("change", update);
  }, []);
  return reduced;
}

function useNearViewport(ref: { current: HTMLElement | null }): boolean {
  const [near, setNear] = useState(() => typeof IntersectionObserver === "undefined");
  useEffect(() => {
    if (near || !ref.current || typeof IntersectionObserver === "undefined") return;
    const observer = new IntersectionObserver((entries) => {
      if (entries.some((entry) => entry.isIntersecting)) {
        setNear(true);
        observer.disconnect();
      }
    }, { rootMargin: "180px" });
    observer.observe(ref.current);
    return () => observer.disconnect();
  }, [near, ref]);
  return near;
}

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
  const panel = useRef<HTMLDivElement>(null);
  const canvas = useRef<HTMLCanvasElement>(null);
  const near = useNearViewport(panel);
  useEffect(() => {
    if (!hasData || !near || !canvas.current) return;
    const chart = new Chart(canvas.current, config(canvas.current));
    return () => chart.destroy();
  }, [hasData, near, config]);
  return (
    <section class="card" ref={panel} aria-label={title}>
      <div class="card-body">
        <h2 class="card-title"><span class={`${icon} text-fg-subtle`} aria-hidden="true" /> {title}</h2>
        {description && <p class="mt-1.5 mb-4 text-xs leading-5 text-fg-subtle">{description}</p>}
        <div class={`relative mt-4 h-64${hasData ? "" : " hidden"}`}>
          <canvas ref={canvas} role="img" aria-label={title} />
        </div>
        {!hasData && <EmptyState title={emptyText} description="Try a wider time range or clear a dimension filter." />}
      </div>
    </section>
  );
}

const gaps = (series: number[]) => series.map((value) => (value > 0 ? value : null));
const any = (series: number[]) => series.some((value) => value > 0);

export function UsageCharts({ data }: { data: UsageChart }) {
  const dark = useColorScheme();
  const reducedMotion = useReducedMotion();
  const labels = data.labels || [];
  const theme = useMemo(() => {
    // Read the semantic CSS variables so automatic light/dark mode also themes charts.
    void dark;
    const accent = cssColor("--accent", "#0f766e");
    const info = cssColor("--info", "#126694");
    const success = cssColor("--success", "#167149");
    const warning = cssColor("--warning", "#92510a");
    const violet = cssColor("--violet", "#7154b8");
    const tick = { color: cssColor("--chart-tick", "#647780"), font: { size: 11 } };
    const grid = { color: cssColor("--chart-grid", "#dfe7ea"), lineWidth: 1 };
    const tooltip = {
      backgroundColor: cssColor("--tooltip-bg", "#17242b"),
      borderColor: cssColor("--edge-strong", "#40545f"),
      borderWidth: 1,
      titleColor: cssColor("--tooltip-fg", "#f4f7f9"),
      bodyColor: cssColor("--tooltip-fg", "#f4f7f9"),
      padding: 12,
      cornerRadius: 8,
      displayColors: true,
      boxPadding: 4,
    };
    const legend = {
      onClick: (_event: unknown, item: { datasetIndex?: number }, legend: { chart: Chart }) => {
        const index = item.datasetIndex;
        if (index === undefined) return;
        const visible = legend.chart.isDatasetVisible(index);
        legend.chart.setDatasetVisibility(index, !visible);
        legend.chart.update();
      },
      labels: { color: tick.color, usePointStyle: true, pointStyle: "circle", boxWidth: 6, boxHeight: 6, padding: 16 },
    };
    const scales = (stacked = false) => ({
      x: { ticks: tick, grid: { display: false }, stacked, border: { display: false } },
      y: { ticks: tick, grid, beginAtZero: true, stacked, border: { display: false } },
    });
    const line = (label: string, values: (number | null)[], color: string) => ({
      label,
      data: values,
      borderColor: color,
      backgroundColor: `${color}20`,
      borderWidth: 2,
      tension: 0.32,
      fill: true,
      pointRadius: 2,
      pointHoverRadius: 4,
      pointBackgroundColor: color,
    });
    return { accent, info, success, warning, violet, tooltip, legend, scales, line, animation: reducedMotion ? (false as const) : { duration: 220 } };
  }, [dark, reducedMotion]);

  const tokensConfig = useMemo<ChartConfigFactory>(() => {
    const uncached = labels.map((_, index) => Math.max(0, (data.input[index] || 0) - (data.cache[index] || 0)));
    return () => ({
      type: "bar",
      data: { labels, datasets: [
        { label: "uncached input", data: uncached, backgroundColor: theme.info, stack: "input", borderRadius: 4, maxBarThickness: 28 },
        { label: "cached input", data: data.cache, backgroundColor: theme.warning, stack: "input", borderRadius: 4, maxBarThickness: 28 },
        { label: "output", data: data.output, backgroundColor: theme.success, stack: "output", borderRadius: 4, maxBarThickness: 28 },
      ] },
      options: { animation: theme.animation, responsive: true, maintainAspectRatio: false, interaction: { intersect: false, mode: "index" }, plugins: { legend: theme.legend, tooltip: theme.tooltip }, scales: theme.scales(true) },
    });
  }, [data, theme]);
  const callsConfig = useMemo<ChartConfigFactory>(() => () => ({
    type: "line",
    data: { labels, datasets: [theme.line("calls", data.calls, theme.accent)] },
    options: { animation: theme.animation, responsive: true, maintainAspectRatio: false, interaction: { intersect: false, mode: "index" }, plugins: { legend: theme.legend, tooltip: theme.tooltip }, scales: theme.scales() },
  }), [data, theme]);
  const latencyConfig = useMemo<ChartConfigFactory>(() => () => ({
    type: "line",
    data: { labels, datasets: [theme.line("avg first token latency (ms)", gaps(data.first_token), theme.violet)] },
    options: { animation: theme.animation, responsive: true, maintainAspectRatio: false, interaction: { intersect: false, mode: "index" }, plugins: { legend: theme.legend, tooltip: theme.tooltip }, scales: theme.scales() },
  }), [data, theme]);
  const speedConfig = useMemo<ChartConfigFactory>(() => () => ({
    type: "line",
    data: { labels, datasets: [theme.line("avg output speed (tok/s)", gaps(data.output_speed), theme.warning)] },
    options: { animation: theme.animation, responsive: true, maintainAspectRatio: false, interaction: { intersect: false, mode: "index" }, plugins: { legend: theme.legend, tooltip: theme.tooltip }, scales: theme.scales() },
  }), [data, theme]);
  return (
    <div class="grid grid-cols-1 gap-5 lg:grid-cols-2">
      <ChartPanel title="Tokens by period" description="Cached and uncached input are stacked separately from output." icon="icon-[lucide--chart-column]" emptyText="No token data in this range" hasData={labels.length > 0 && (any(data.input) || any(data.output))} config={tokensConfig} />
      <ChartPanel title="Calls by period" icon="icon-[lucide--chart-line]" emptyText="No calls in this range" hasData={labels.length > 0 && any(data.calls)} config={callsConfig} />
      <ChartPanel title="First token latency" description="Average for measurable SSE/NDJSON calls with output tokens; JSON calls are excluded." icon="icon-[lucide--timer]" emptyText="No latency data in this range" hasData={labels.length > 0 && any(data.first_token)} config={latencyConfig} />
      <ChartPanel title="Streaming output speed" description="Completed, error-free streams with a protocol marker and a measurable observation window." icon="icon-[lucide--gauge]" emptyText="No speed data in this range" hasData={labels.length > 0 && any(data.output_speed)} config={speedConfig} />
    </div>
  );
}
