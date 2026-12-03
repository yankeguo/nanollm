export const detailPreviewLimit = 4 * 1024 * 1024;

const encoder = new TextEncoder();
const decoder = new TextDecoder();

// Count UTF-8 bytes without allocating a full Uint8Array for multi-MiB bodies.
export function textByteLength(text: string): number {
  let bytes = 0;
  for (let i = 0; i < text.length; i++) {
    const code = text.charCodeAt(i);
    if (code < 0x80) {
      bytes += 1;
    } else if (code < 0x800) {
      bytes += 2;
    } else if (code >= 0xd800 && code <= 0xdbff && i + 1 < text.length) {
      const low = text.charCodeAt(i + 1);
      if (low >= 0xdc00 && low <= 0xdfff) {
        bytes += 4;
        i += 1;
      } else {
        bytes += 3;
      }
    } else {
      bytes += 3;
    }
  }
  return bytes;
}

export function textPreview(text: string, limit = detailPreviewLimit): { visible: string; totalBytes: number; truncated: boolean } {
  const totalBytes = textByteLength(text);
  if (totalBytes <= limit) return { visible: text, totalBytes, truncated: false };
  // At most limit UTF-16 code units are needed for a limit-byte UTF-8 prefix.
  const prefixBytes = encoder.encode(text.slice(0, limit));
  return { visible: decoder.decode(prefixBytes.slice(0, limit)), totalBytes, truncated: true };
}

export function formatByteSize(bytes: number, largeUnitDigits = 2): string {
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let value = Math.max(0, bytes);
  let unit = 0;
  while (value >= 1024 && unit < units.length - 1) {
    value /= 1024;
    unit++;
  }
  if (unit === 0) return `${Math.trunc(value)} B`;
  const digits = unit >= 2 ? largeUnitDigits : 1;
  return `${value.toFixed(digits)} ${units[unit]}`;
}
