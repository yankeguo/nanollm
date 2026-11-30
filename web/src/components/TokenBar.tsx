import { formatNum } from "../lib/format";

export function TokenBar({ input, cache, output }: { input: number; cache: number; output?: number }) {
  const safeInput = Math.max(0, input);
  const safeCache = Math.max(0, Math.min(safeInput, cache));
  const percent = safeInput <= 0 ? 0 : Math.max(0, Math.min(100, Math.trunc((safeCache * 100) / safeInput)));
  if (output === undefined) {
    return (
      <>
        <div class="inbar" role="img" aria-label={`${formatNum(safeCache)} of ${formatNum(safeInput)} input tokens cached (${percent}%)`}>
          <i style={{ width: `${percent}%` }} />
        </div>
        <div class="sub">{formatNum(cache)} cached · {percent}%</div>
      </>
    );
  }
  const safeOutput = Math.max(0, output);
  const total = safeInput + safeOutput;
  const width = (value: number) => `${total > 0 ? (value / total) * 100 : 0}%`;
  const uncached = Math.max(0, safeInput - safeCache);
  return (
    <div class="mt-3">
      <div class="tokenbar" role="img" aria-label={`${formatNum(safeCache)} cached, ${formatNum(uncached)} uncached input, ${formatNum(safeOutput)} output tokens`}>
        <span class="tokenbar-cache" style={{ width: width(safeCache) }} title={`Cached input: ${formatNum(safeCache)}`} />
        <span class="tokenbar-input" style={{ width: width(uncached) }} title={`Uncached input: ${formatNum(uncached)}`} />
        <span class="tokenbar-output" style={{ width: width(safeOutput) }} title={`Output: ${formatNum(safeOutput)}`} />
      </div>
      <div class="mt-2 flex flex-wrap gap-x-4 gap-y-1 text-xs text-fg-muted">
        <span><i class="mr-1.5 inline-block size-2 rounded-full bg-warning" /> {formatNum(safeCache)} cached</span>
        <span><i class="mr-1.5 inline-block size-2 rounded-full bg-info" /> {formatNum(uncached)} uncached</span>
        <span><i class="mr-1.5 inline-block size-2 rounded-full bg-success" /> {formatNum(safeOutput)} output</span>
      </div>
    </div>
  );
}
