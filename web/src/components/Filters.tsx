import { useMemo, useState } from "preact/hooks";
import type { FilterData } from "../types";
import { browserTimeZone } from "../lib/format";

function wallParts(date: Date, zone: string): Record<string, string> {
  const parts: Record<string, string> = {};
  new Intl.DateTimeFormat("en-CA", {
    timeZone: zone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  })
    .formatToParts(date)
    .forEach((part) => {
      parts[part.type] = part.value;
    });
  return parts;
}

export function wallValue(date: Date, zone: string): string {
  const p = wallParts(date, zone);
  return `${p.year}-${p.month}-${p.day}T${p.hour}:${p.minute}`;
}

export function instantFromWall(value: string, zone: string): Date | null {
  const match = /^(\d+)-(\d+)-(\d+)T(\d+):(\d+)/.exec(value);
  if (!match) return null;
  const target = Date.UTC(+match[1], +match[2] - 1, +match[3], +match[4], +match[5]);
  let guess = target;
  for (let i = 0; i < 3; i++) {
    const p = wallParts(new Date(guess), zone);
    const diff = target - Date.UTC(+p.year, +p.month - 1, +p.day, +p.hour, +p.minute);
    if (!diff) break;
    guess += diff;
  }
  return new Date(guess);
}

export function filterURL(filter: FilterData, patch: Partial<FilterData> = {}): string {
  const next = { ...filter, ...patch };
  const params = new URLSearchParams();
  const defaultRange = filter.action === "/calls" ? "all" : "7d";
  if (next.range && next.range !== defaultRange) params.set("range", next.range);
  if (next.range === "custom") {
    if (next.from_rfc) params.set("from", next.from_rfc);
    if (next.to_rfc) params.set("to", next.to_rfc);
    if (next.tz && next.tz !== "UTC") params.set("tz", next.tz);
  }
  for (const [key, value] of [
    ["model", next.model],
    ["provider", next.provider],
    ["api_key", next.api_key],
    ["outcome", next.outcome],
  ] as const) {
    if (value) params.set(key, value);
  }
  const query = params.toString();
  return filter.action + (query ? `?${query}` : "");
}

function DimensionSelect({
  label,
  name,
  value,
  options,
  onChange,
}: {
  label: string;
  name: "model" | "provider" | "api_key" | "outcome";
  value: string;
  options: string[];
  onChange: (name: "model" | "provider" | "api_key" | "outcome", value: string) => void;
}) {
  const all = useMemo(() => Array.from(new Set([...(value ? [value] : []), ...options])), [options, value]);
  return (
    <label class="flex items-center gap-2 text-sm text-zinc-400">
      {label}
      <select
        name={name}
        aria-label={`${label} filter`}
        class={`input input-sm input-auto${value ? " input-active" : ""}`}
        value={value}
        onChange={(event) => onChange(name, event.currentTarget.value)}
      >
        <option value="">Any</option>
        {name === "outcome"
          ? [
              ["ok", "ok"],
              ["error", "error"],
              ["canceled", "canceled"],
              ["no_response", "no response"],
            ].map(([option, text]) => <option value={option}>{text}</option>)
          : all.map((option) => <option value={option}>{option}</option>)}
      </select>
    </label>
  );
}

export function Filters({ filter, onNavigate }: { filter: FilterData; onNavigate: (url: string) => void }) {
  const initialZone = filter.tz_explicit ? filter.tz : browserTimeZone();
  const [range, setRange] = useState(filter.range);
  const [zone, setZone] = useState(initialZone || "UTC");
  const zoned = (rfc: string, fallback: string) => {
    if (!rfc) return fallback;
    const date = new Date(rfc);
    return Number.isNaN(date.getTime()) ? fallback : wallValue(date, initialZone);
  };
  const [from, setFrom] = useState(() => zoned(filter.from_rfc, filter.from_local));
  const [to, setTo] = useState(() => zoned(filter.to_rfc, filter.to_local));
  const zones = useMemo(() => {
    let supported: string[] = [];
    try {
      supported = (Intl as unknown as { supportedValuesOf?: (kind: "timeZone") => string[] }).supportedValuesOf?.("timeZone") || [];
    } catch {
      // The current and UTC options are sufficient on older engines.
    }
    return Array.from(new Set(["UTC", initialZone, ...supported])).filter(Boolean);
  }, [initialZone]);

  const changeRange = (next: string) => {
    setRange(next);
    if (next !== "custom") onNavigate(filterURL(filter, { range: next }));
  };
  const changeZone = (next: string) => {
    setZone(next);
    for (const [rfc, set] of [
      [filter.from_rfc, setFrom],
      [filter.to_rfc, setTo],
    ] as const) {
      if (!rfc) continue;
      const date = new Date(rfc);
      if (!Number.isNaN(date.getTime())) set(wallValue(date, next));
    }
  };
  const applyCustom = (event: SubmitEvent) => {
    event.preventDefault();
    const fromDate = instantFromWall(from, zone);
    const toDate = instantFromWall(to, zone);
    if (!fromDate || !toDate || Number.isNaN(fromDate.getTime()) || Number.isNaN(toDate.getTime())) return;
    onNavigate(
      filterURL(filter, {
        range: "custom",
        from_rfc: fromDate.toISOString(),
        to_rfc: toDate.toISOString(),
        tz: zone,
        tz_explicit: true,
      }),
    );
  };
  const dimension = (name: "model" | "provider" | "api_key" | "outcome", value: string) => {
    onNavigate(filterURL(filter, { [name]: value }));
  };

  return (
    <>
      <div class="card mb-4 px-4 py-3">
        <form class="rangefilter flex flex-wrap items-center gap-2" onSubmit={applyCustom}>
          <span class="icon-[lucide--calendar] text-zinc-500" />
          <select name="range" aria-label="Time range" class="input input-sm input-auto" value={range} onChange={(e) => changeRange(e.currentTarget.value)}>
            {filter.range_options.map((option) => <option value={option}>{option}</option>)}
          </select>
          {range === "custom" && (
            <span class="custombits flex flex-wrap items-center gap-2">
              <input type="datetime-local" aria-label="From" class="input input-sm w-48" value={from} onInput={(e) => setFrom(e.currentTarget.value)} required />
              <input type="datetime-local" aria-label="To" class="input input-sm w-48" value={to} onInput={(e) => setTo(e.currentTarget.value)} required />
              <select name="tz" aria-label="Timezone" class="input input-sm input-auto" value={zone} onChange={(e) => changeZone(e.currentTarget.value)}>
                {zones.map((item) => <option value={item}>{item}</option>)}
              </select>
              <button type="submit" class="btn btn-sm btn-primary" title="Apply range"><span class="icon-[lucide--check]" /> Apply</button>
            </span>
          )}
        </form>
      </div>
      <div class="card mb-6">
        <div class="flex flex-wrap items-center gap-x-6 gap-y-2 px-4 py-3">
          <form class="dim-filter flex flex-wrap items-center gap-x-5 gap-y-2" onSubmit={(e) => e.preventDefault()}>
            <span class="text-xs font-semibold tracking-wider text-zinc-500 uppercase"><span class="icon-[lucide--filter]" /> Filter</span>
            <DimensionSelect label="Model" name="model" value={filter.model} options={filter.model_options} onChange={dimension} />
            <DimensionSelect label="Provider" name="provider" value={filter.provider} options={filter.provider_options} onChange={dimension} />
            <DimensionSelect label="API key" name="api_key" value={filter.api_key} options={filter.key_options} onChange={dimension} />
            <DimensionSelect label="Outcome" name="outcome" value={filter.outcome} options={[]} onChange={dimension} />
          </form>
        </div>
      </div>
    </>
  );
}
