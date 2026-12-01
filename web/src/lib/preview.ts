export const detailPreviewLimit = 4 * 1024 * 1024;

const encoder = new TextEncoder();
const decoder = new TextDecoder();

export function textByteLength(text: string): number {
  return encoder.encode(text).length;
}

export function textPreview(text: string, limit = detailPreviewLimit): { visible: string; totalBytes: number; truncated: boolean } {
  const bytes = encoder.encode(text);
  if (bytes.length <= limit) return { visible: text, totalBytes: bytes.length, truncated: false };
  return { visible: decoder.decode(bytes.slice(0, limit)), totalBytes: bytes.length, truncated: true };
}

export function formatByteSize(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`;
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`;
  return `${(bytes / (1024 * 1024)).toFixed(2)} MiB`;
}
