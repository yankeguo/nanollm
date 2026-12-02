import { formatNum } from "../lib/format";

export function TokenBar({ input, cache, output }: { input: number; cache: number; output?: number }) {
  const safeInput = Math.max(0, input);
  const safeCache = Math.max(0, Math.min(safeInput, cache));
  const uncached = Math.max(0, safeInput - safeCache);
  const percent = safeInput <= 0 ? 0 : Math.max(0, Math.min(100, Math.trunc((safeCache * 100) / safeInput)));
  const uncachedPercent = safeInput > 0 ? 100 - percent : 0;
  if (output === undefined) {
    const label = `${formatNum(safeCache)} cached (${percent}%), ${formatNum(uncached)} uncached (${uncachedPercent}%) of ${formatNum(safeInput)} input tokens`;
    return (
      <div class="flex flex-col items-end gap-0">
        <div class="inbar" role="img" aria-label={label} title={label}>
          {safeCache > 0 && <i class="inbar-cache" style={{ width: `${percent}%` }} title={`Cached input: ${formatNum(safeCache)} (${percent}%)`} aria-hidden="true" />}
          {uncached > 0 && <i class="inbar-uncached" style={{ width: `${uncachedPercent}%` }} title={`Uncached input: ${formatNum(uncached)} (${uncachedPercent}%)`} aria-hidden="true" />}
        </div>
        <div class="sub">{formatNum(cache)} cached · {percent}%</div>
      </div>
    );
  }
  const safeOutput = Math.max(0, output);
  const total = safeInput + safeOutput;
  const width = (value: number) => `${total > 0 ? (value / total) * 100 : 0}%`;
  const outputPercent = total > 0 ? Math.trunc((safeOutput * 100) / total) : 0;
  const label = `${formatNum(safeCache)} cached (${percent}% of input), ${formatNum(uncached)} uncached input (${uncachedPercent}% of input), ${formatNum(safeOutput)} output (${outputPercent}% of ${formatNum(total)} total tokens)`;
  return (
    <div class="token-composition">
      <div class="mb-3 flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
        <h2 class="card-title">Token composition</h2>
        <span class="tnum text-xs text-fg-subtle">{formatNum(total)} total tokens</span>
      </div>
      <div class="tokenbar" role="img" aria-label={label} title={label}>
        {safeCache > 0 && <span class="tokenbar-cache" style={{ width: width(safeCache) }} title={`Cached input: ${formatNum(safeCache)} (${percent}% of input)`} />}
        {uncached > 0 && <span class="tokenbar-uncached" style={{ width: width(uncached) }} title={`Uncached input: ${formatNum(uncached)} (${uncachedPercent}% of input)`} />}
        {safeOutput > 0 && <span class="tokenbar-output" style={{ width: width(safeOutput) }} title={`Output: ${formatNum(safeOutput)} (${outputPercent}% of total)`} />}
      </div>
      <ul class="token-legend" aria-label="Token breakdown">
        <li title={`${percent}% of input tokens`}>
          <i class="token-legend-dot bg-token-cache" aria-hidden="true" />
          <div class="token-legend-content"><div class="token-legend-value"><span>Cached input</span><strong class="tnum">{formatNum(safeCache)}</strong></div><div class="token-legend-note">{percent}% of input</div></div>
        </li>
        <li title={`${uncachedPercent}% of input tokens`}>
          <i class="token-legend-dot bg-token-uncached" aria-hidden="true" />
          <div class="token-legend-content"><div class="token-legend-value"><span>Uncached input</span><strong class="tnum">{formatNum(uncached)}</strong></div><div class="token-legend-note">{uncachedPercent}% of input</div></div>
        </li>
        <li class="token-legend-output" title={`${outputPercent}% of total tokens; output value shown above`}>
          <i class="token-legend-dot bg-token-output" aria-hidden="true" />
          <div class="token-legend-content"><div class="token-legend-value"><span>Output share</span><strong class="tnum">{outputPercent}%</strong></div><div class="token-legend-note">of total tokens</div></div>
        </li>
      </ul>
    </div>
  );
}
