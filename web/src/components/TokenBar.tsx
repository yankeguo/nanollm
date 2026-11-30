import { formatNum } from "../lib/format";

export function TokenBar({ input, cache }: { input: number; cache: number }) {
  const percent = input <= 0 ? 0 : Math.max(0, Math.min(100, Math.trunc((cache * 100) / input)));
  return (
    <>
      <div class="inbar"><i style={{ width: `${percent}%` }} /></div>
      <div class="sub">{formatNum(cache)} cached · {percent}%</div>
    </>
  );
}
