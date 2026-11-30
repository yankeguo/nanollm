export function formatNum(value: number): string {
  return Math.trunc(value).toLocaleString("en-US");
}

export function formatMs(ms: number): string {
  if (ms <= 0) return "—";
  if (ms < 1000) return `${Math.trunc(ms)}ms`;
  return `${(ms / 1000).toFixed(2)}s`;
}

export function formatSpeed(value: number): string {
  return value > 0 ? `${value.toFixed(1)} tok/s` : "—";
}

export function statusClass(status: number): string {
  if (status === 0) return "badge-muted";
  return status >= 200 && status < 300 ? "badge-ok" : "badge-err";
}

export function callErrorClass(status: number, error: string): string {
  if (!error) return "";
  return error === "canceled" && status >= 200 && status < 300 ? "text-fg-subtle" : "text-danger";
}

export function browserTimeZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || "UTC";
  } catch {
    return "UTC";
  }
}

export function LocalTime({ value, seconds = true }: { value: string; seconds?: boolean }) {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return <time dateTime={value}>{value}</time>;
  const formatted = new Intl.DateTimeFormat(undefined, {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    second: seconds ? "2-digit" : undefined,
    hourCycle: "h23",
  }).format(date);
  return (
    <time dateTime={date.toISOString()} title={date.toString()}>
      {formatted}
    </time>
  );
}

export function prettyJSON(raw: string): string {
  if (!raw) return "";
  try {
    const value = JSON.parse(raw);
    return typeof value === "string" ? value : JSON.stringify(value, null, 2);
  } catch {
    return raw;
  }
}
