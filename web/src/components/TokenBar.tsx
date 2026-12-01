import { formatNum } from "../lib/format";

export function TokenBar({ input, cache, output }: { input: number; cache: number; output?: number }) {
  const safeInput = Math.max(0, input);
  const safeCache = Math.max(0, Math.min(safeInput, cache));
  const percent = safeInput <= 0 ? 0 : Math.max(0, Math.min(100, Math.trunc((safeCache * 100) / safeInput)));
  if (output === undefined) {
    const label = `${formatNum(safeCache)} of ${formatNum(safeInput)} input tokens cached (${percent}%)`;
    return (
      <div class="flex flex-col items-end gap-0">
        <div class="inbar" role="img" aria-label={label} title={label}>
          {safeCache > 0 && <i style={{ width: `${percent}%` }} />}
        </div>
        <div class="sub">{formatNum(cache)} cached · {percent}%</div>
      </div>
    );
  }
  const safeOutput = Math.max(0, output);
  const total = safeInput + safeOutput;
  const width = (value: number) => `${total > 0 ? (value / total) * 100 : 0}%`;
  const uncached = Math.max(0, safeInput - safeCache);
  const uncachedPercent = safeInput > 0 ? 100 - percent : 0;
  const outputPercent = total > 0 ? Math.trunc((safeOutput * 100) / total) : 0;
  const label = `${formatNum(safeCache)} cached (${percent}% of input), ${formatNum(uncached)} uncached input (${uncachedPercent}% of input), ${formatNum(safeOutput)} output (${outputPercent}% of ${formatNum(total)} total tokens)`;
  return (
    <div class="mt-3">
      <div class="tokenbar" role="img" aria-label={label} title={label}>
        {safeCache > 0 && <span class="tokenbar-cache" style={{ width: width(safeCache) }} title={`Cached input: ${formatNum(safeCache)} (${percent}% of input)`} />}
        {uncached > 0 && <span class="tokenbar-input" style={{ width: width(uncached) }} title={`Uncached input: ${formatNum(uncached)} (${uncachedPercent}% of input)`} />}
        {safeOutput > 0 && <span class="tokenbar-output" style={{ width: width(safeOutput) }} title={`Output: ${formatNum(safeOutput)} (${outputPercent}% of total)`} />}
      </div>
      <ul class="tnum mt-2 flex flex-wrap gap-x-4 gap-y-1 text-xs text-fg-muted" aria-label="Token breakdown">
        <li title={`${percent}% of input tokens`}><i class="mr-1.5 inline-block size-2.5 rounded-full bg-violet" aria-hidden="true" /> {formatNum(safeCache)} cached ({percent}%)</li>
        <li title={`${uncachedPercent}% of input tokens`}><i class="mr-1.5 inline-block size-2.5 rounded-full bg-accent" aria-hidden="true" /> {formatNum(uncached)} uncached ({uncachedPercent}%)</li>
        <li title={`${outputPercent}% of total tokens`}><i class="mr-1.5 inline-block size-2.5 rounded-full bg-success" aria-hidden="true" /> {formatNum(safeOutput)} output ({outputPercent}%)</li>
      </ul>
    </div>
  );
}
