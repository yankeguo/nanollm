import type { VNode } from "preact";
import { useMemo } from "preact/hooks";
import { CopyButton } from "./CopyButton";

function JsonValue({ value }: { value: unknown }): VNode {
  if (value !== null && typeof value === "object") {
    const array = Array.isArray(value);
    const entries: Array<[string, unknown]> = array
      ? value.map((item, index) => [`${index}`, item])
      : Object.entries(value);
    const open = array ? "[" : "{";
    const close = array ? "]" : "}";
    return (
      <details class="json-node" open>
        <summary class="cursor-pointer select-none">
          <span>{open}</span>
          <span class="ml-2 text-fg-subtle">… {entries.length} {array ? "items" : "keys"} {close}</span>
        </summary>
        <div class="ml-3 border-l border-edge pl-4">
          {entries.map(([key, item], index) => (
            <div key={key}>
              {!array && <><span class="json-key">{JSON.stringify(key)}</span><span>: </span></>}
              <JsonValue value={item} />
              {index < entries.length - 1 ? "," : ""}
            </div>
          ))}
        </div>
        <span>{close}</span>
      </details>
    );
  }
  if (typeof value === "string") return <span class="json-string">{JSON.stringify(value)}</span>;
  if (typeof value === "number") return <span class="json-number">{JSON.stringify(value)}</span>;
  if (typeof value === "boolean") return <span class="json-boolean">{String(value)}</span>;
  return <span class="json-null">null</span>;
}

const maxTreeNodes = 1500;
const maxTreeDepth = 10;

function canRenderTree(root: unknown): boolean {
  let count = 0;
  const pending: Array<{ value: unknown; depth: number }> = [{ value: root, depth: 0 }];
  while (pending.length) {
    const current = pending.pop()!;
    count++;
    if (count > maxTreeNodes || current.depth > maxTreeDepth) return false;
    if (current.value === null || typeof current.value !== "object") continue;
    for (const key in current.value) {
      if (!Object.prototype.hasOwnProperty.call(current.value, key)) continue;
      pending.push({ value: (current.value as Record<string, unknown>)[key], depth: current.depth + 1 });
      if (pending.length > maxTreeNodes) return false;
    }
  }
  return true;
}

export function JsonView({ text }: { text: string }) {
  const parsed = useMemo(() => {
    try {
      const value: unknown = JSON.parse(text);
      const formatted = JSON.stringify(value, null, 2);
      return { valid: true, tree: canRenderTree(value), value, formatted };
    } catch {
      return { valid: false, tree: false, value: null, formatted: text };
    }
  }, [text]);

  return (
    <div class="group/code relative" data-testid="json-view">
      <pre class="codebox"><code>{parsed.valid && parsed.tree ? <JsonValue value={parsed.value} /> : parsed.formatted}</code></pre>
      <CopyButton text={parsed.formatted} />
    </div>
  );
}
