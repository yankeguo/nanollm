import { useEffect, useMemo, useRef, useState } from "preact/hooks";
import type { FilterData } from "../types";
import { browserTimeZone } from "../lib/format";

function wallParts(date: Date, zone: string): Record<string, string> {
  const parts: Record<string, string> = {};
  const options: Intl.DateTimeFormatOptions = {
    timeZone: zone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  };
  let formatter: Intl.DateTimeFormat;
  try {
    formatter = new Intl.DateTimeFormat("en-CA", options);
  } catch {
    formatter = new Intl.DateTimeFormat("en-CA", { ...options, timeZone: "UTC" });
  }
  formatter.formatToParts(date).forEach((part) => {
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

const defaultRange = "7d";

export function filterURL(filter: FilterData, patch: Partial<FilterData> = {}): string {
  const next = { ...filter, ...patch };
  const params = new URLSearchParams();
  if (next.range && next.range !== defaultRange) params.set("range", next.range);
  if (next.range === "custom") {
    if (next.from_rfc) params.set("from", next.from_rfc);
    if (next.to_rfc) params.set("to", next.to_rfc);
  }
  if (next.tz && next.tz !== "UTC") params.set("tz", next.tz);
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

type Dimension = "model" | "provider" | "api_key" | "outcome";

function DimensionSelect({
  label,
  name,
  value,
  options,
  onChange,
}: {
  label: string;
  name: Dimension;
  value: string;
  options: string[];
  onChange: (name: Dimension, value: string) => void;
}) {
  const all = useMemo(() => Array.from(new Set([...(value ? [value] : []), ...options])), [options, value]);
  return (
    <label class="flex min-w-36 flex-1 flex-col gap-1.5 text-xs font-medium text-fg-subtle">
      {label}
      <select
        name={name}
        aria-label={`${label} filter`}
        class={`input input-sm${value ? " input-active" : ""}`}
        value={value}
        onChange={(event) => onChange(name, event.currentTarget.value)}
      >
        <option value="">Any {label.toLowerCase()}</option>
        {name === "outcome"
          ? [
              ["ok", "Success"],
              ["error", "Error"],
              ["canceled", "Canceled"],
              ["no_response", "No response"],
            ].map(([option, text]) => <option key={option} value={option}>{text}</option>)
          : all.map((option) => <option key={option} value={option}>{option}</option>)}
      </select>
    </label>
  );
}

function zonedWall(rfc: string, fallback: string, zone: string): string {
  if (!rfc) return fallback;
  const date = new Date(rfc);
  return Number.isNaN(date.getTime()) ? fallback : wallValue(date, zone);
}

export function WindowFilter({ filter, onNavigate }: { filter: FilterData; onNavigate: (url: string) => void }) {
  const initialZone = (filter.tz_explicit ? filter.tz : browserTimeZone()) || "UTC";
  const [range, setRange] = useState(filter.range);
  const [zone, setZone] = useState(initialZone);
  const [rangeError, setRangeError] = useState("");
  const optionRefs = useRef<(HTMLButtonElement | null)[]>([]);
  const [from, setFrom] = useState(() => zonedWall(filter.from_rfc, filter.from_local, initialZone));
  const [to, setTo] = useState(() => zonedWall(filter.to_rfc, filter.to_local, initialZone));
  useEffect(() => {
    const nextZone = (filter.tz_explicit ? filter.tz : browserTimeZone()) || "UTC";
    setRange(filter.range);
    setZone(nextZone);
    setRangeError("");
    setFrom(zonedWall(filter.from_rfc, filter.from_local, nextZone));
    setTo(zonedWall(filter.to_rfc, filter.to_local, nextZone));
  }, [filter.range, filter.from_rfc, filter.to_rfc, filter.from_local, filter.to_local, filter.tz, filter.tz_explicit]);
  const zones = useMemo(() => {
    let supported: string[] = [];
    try {
      supported = (Intl as unknown as { supportedValuesOf?: (kind: "timeZone") => string[] }).supportedValuesOf?.("timeZone") || [];
    } catch {
      // UTC and the current zone remain available on older engines.
    }
    return Array.from(new Set(["UTC", initialZone, ...supported])).filter(Boolean);
  }, [initialZone]);

  const changeRange = (next: string) => {
    setRange(next);
    setRangeError("");
    if (next !== "custom") onNavigate(filterURL(filter, { range: next }));
  };
  const rangeKeyDown = (event: KeyboardEvent, index: number) => {
    let next: number;
    if (event.key === "ArrowLeft") next = (index - 1 + filter.range_options.length) % filter.range_options.length;
    else if (event.key === "ArrowRight") next = (index + 1) % filter.range_options.length;
    else if (event.key === "Home") next = 0;
    else if (event.key === "End") next = filter.range_options.length - 1;
    else return;
    event.preventDefault();
    optionRefs.current[next]?.focus();
    changeRange(filter.range_options[next]!);
  };
  const changeZone = (next: string) => {
    const convert = (current: string, fallbackRFC: string, set: (value: string) => void) => {
      const edited = instantFromWall(current, zone);
      if (edited && !Number.isNaN(edited.getTime())) {
        set(wallValue(edited, next));
        return;
      }
      if (!fallbackRFC) return;
      const date = new Date(fallbackRFC);
      if (!Number.isNaN(date.getTime())) set(wallValue(date, next));
    };
    convert(from, filter.from_rfc, setFrom);
    convert(to, filter.to_rfc, setTo);
    setZone(next);
  };
  const applyCustom = (event: SubmitEvent) => {
    event.preventDefault();
    const fromDate = instantFromWall(from, zone);
    const toDate = instantFromWall(to, zone);
    if (!fromDate || !toDate || Number.isNaN(fromDate.getTime()) || Number.isNaN(toDate.getTime())) {
      setRangeError("Enter a valid start and end time.");
      return;
    }
    if (fromDate >= toDate) {
      setRangeError("The end time must be later than the start time.");
      return;
    }
    setRangeError("");
    onNavigate(filterURL(filter, {
      range: "custom",
      from_rfc: fromDate.toISOString(),
      to_rfc: toDate.toISOString(),
      tz: zone,
      tz_explicit: true,
    }));
  };
  return (
    <div class={`window-filter relative flex w-full flex-col items-stretch gap-3 sm:w-auto sm:items-end ${range === "custom" ? rangeError ? "sm:mb-32" : "sm:mb-[4.5rem]" : ""}`}>
      <div class="flex flex-wrap items-center gap-2 sm:justify-end" data-testid="window-filter-controls">
        <span class="mr-1 inline-flex items-center gap-1.5 text-xs font-semibold text-fg-muted"><span class="icon-[lucide--calendar-range] text-fg-subtle" aria-hidden="true" /> Window</span>
        <div class="inline-flex items-center gap-1 rounded-lg border border-edge bg-surface-inset p-1 shadow-sm" role="radiogroup" aria-label="Time range">
          {filter.range_options.map((option, index) => {
            const checked = range === option;
            const label = option === "all" ? "All" : option === "custom" ? "Custom" : option;
            return (
              <button
                key={option}
                ref={(element) => { optionRefs.current[index] = element; }}
                type="button"
                role="radio"
                aria-checked={checked}
                tabIndex={checked ? 0 : -1}
                class={`inline-flex min-h-8 cursor-pointer items-center justify-center rounded-md px-2 text-xs font-semibold whitespace-nowrap sm:px-3 ${checked ? "bg-accent text-on-accent shadow-sm" : "bg-transparent text-fg-muted hover:bg-surface-raised hover:text-fg"}`}
                onClick={() => changeRange(option)}
                onKeyDown={(event) => rangeKeyDown(event, index)}
              >
                {label}
              </button>
            );
          })}
        </div>
      </div>
      {range === "custom" && (
        <form class="rangefilter custombits flex flex-wrap items-center gap-2 rounded-xl border border-edge bg-surface p-3 shadow-sm sm:absolute sm:right-0 sm:top-full sm:z-10 sm:mt-3 sm:w-max sm:max-w-[calc(100vw-2rem)] sm:justify-end" aria-label="Custom time range" onSubmit={applyCustom}>
          <input type="datetime-local" aria-label="From" aria-describedby={rangeError ? "custom-range-error" : undefined} class="input input-sm w-full sm:w-44" value={from} onInput={(e) => setFrom(e.currentTarget.value)} required />
          <span class="text-fg-subtle" aria-hidden="true">→</span>
          <input type="datetime-local" aria-label="To" aria-describedby={rangeError ? "custom-range-error" : undefined} class="input input-sm w-full sm:w-44" value={to} onInput={(e) => setTo(e.currentTarget.value)} required />
          <select name="tz" aria-label="Timezone" class="input input-sm w-full sm:w-44" value={zone} onChange={(e) => changeZone(e.currentTarget.value)}>
            {zones.map((item) => <option key={item} value={item}>{item}</option>)}
          </select>
          <button type="submit" class="btn btn-sm btn-primary" title="Apply range"><span class="icon-[lucide--check]" /> Apply</button>
          {rangeError && <p id="custom-range-error" class="w-full rounded-lg bg-danger-soft px-3 py-2 text-sm text-danger" role="alert">{rangeError}</p>}
        </form>
      )}
    </div>
  );
}

export function Filters({ filter, onNavigate }: { filter: FilterData; onNavigate: (url: string) => void }) {
  const dimension = (name: Dimension, value: string) => onNavigate(filterURL(filter, { [name]: value }));
  const activeCount = [filter.model, filter.provider, filter.api_key, filter.outcome].filter(Boolean).length + (filter.range !== defaultRange ? 1 : 0);
  return (
    <section class="card mb-6 overflow-hidden" aria-label="Dashboard filters">
      <form class="dim-filter px-4 py-4" onSubmit={(e) => e.preventDefault()}>
        <div class="mb-3 flex min-h-8 flex-wrap items-center justify-between gap-2">
          <span class="mr-1 inline-flex items-center gap-2 text-xs font-semibold text-fg-muted"><span class="icon-[lucide--sliders-horizontal] text-fg-subtle" /> Dimensions</span>
          {activeCount > 0 && (
            <div class="flex items-center gap-2" data-testid="filter-status">
              <span class="filter-chip">{activeCount} active</span>
              <button type="button" class="btn btn-sm btn-ghost" onClick={() => onNavigate(filter.action)}><span class="icon-[lucide--rotate-ccw]" /> Reset</button>
            </div>
          )}
        </div>
        <div class="flex flex-wrap items-end gap-3">
          <DimensionSelect label="Model" name="model" value={filter.model} options={filter.model_options} onChange={dimension} />
          <DimensionSelect label="Provider" name="provider" value={filter.provider} options={filter.provider_options} onChange={dimension} />
          <DimensionSelect label="API key" name="api_key" value={filter.api_key} options={filter.key_options} onChange={dimension} />
          <DimensionSelect label="Outcome" name="outcome" value={filter.outcome} options={[]} onChange={dimension} />
        </div>
      </form>
    </section>
  );
}
