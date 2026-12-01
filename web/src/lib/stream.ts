export type ResponseKind = "json" | "sse" | "ndjson" | "text";

function isJSON(text: string): boolean {
  try {
    JSON.parse(text);
    return true;
  } catch {
    return false;
  }
}

/**
 * Detect a body from its contents first. response_mode is only a tie-breaker
 * for a partially valid NDJSON body; it never turns arbitrary text into a
 * structured response on its own.
 */
export function detectResponseKind(text: string, hint?: string): ResponseKind {
  if (isJSON(text)) return "json";

  const lines = text.split(/\r\n|\n|\r/);
  if (lines.some((line) => /^(?:data|event|id|retry)(?::|$)/.test(line))) return "sse";

  const nonEmpty = lines.filter((line) => line.trim().length > 0);
  if (nonEmpty.length > 1 && nonEmpty.every(isJSON)) return "ndjson";

  // A truncated/corrupt final NDJSON line is still weak content evidence when
  // at least one other complete JSON line exists. The hint alone is not enough.
  if (hint?.trim() === "ndjson" && nonEmpty.length > 1 && nonEmpty.some(isJSON)) return "ndjson";

  return "text";
}
