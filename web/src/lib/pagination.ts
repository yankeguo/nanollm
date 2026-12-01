import type { CallsData } from "../types";

export type PaginationItem = number | "ellipsis";

// Keep the first/last pages and a two-page neighbourhood around the current
// page. A single ellipsis replaces each contiguous omitted range.
export function paginationItems(current: number, totalPages: number): PaginationItem[] {
  if (current < 1 || totalPages < 1 || current > totalPages) return [];
  const wanted = new Set<number>([1, totalPages]);
  for (let page = Math.max(1, current - 2); page <= Math.min(totalPages, current + 2); page++) wanted.add(page);
  const pages = Array.from(wanted).sort((a, b) => a - b);
  const items: PaginationItem[] = [];
  let previous = 0;
  for (const page of pages) {
    if (previous && page - previous > 1) items.push("ellipsis");
    items.push(page);
    previous = page;
  }
  return items;
}

export function numberedPageAccessible(calls: CallsData, page: number): boolean {
  if (page < 1 || page > calls.total_pages || !calls.page_size || !calls.max_offset) return false;
  const headOffset = (page - 1) * calls.page_size;
  const tailOffset = Math.max(0, calls.total - page * calls.page_size);
  const pageRows = Math.min(calls.page_size, calls.total - headOffset);
  if (headOffset <= tailOffset) return headOffset < calls.max_offset;
  return tailOffset + pageRows <= calls.max_offset;
}

// Start from the server-provided filter-only URL so every window/dimension
// parameter survives numeric jumps; navigation state is replaced, never merged
// from stale before/after cursors.
export function numberedPageURL(calls: CallsData, page: number): string {
  if (!numberedPageAccessible(calls, page)) return "";
  const url = new URL(calls.base_url || "/calls", "http://nanollm.invalid");
  url.searchParams.delete("before");
  url.searchParams.delete("after");
  url.searchParams.set("page", String(page));
  return `${url.pathname}${url.search}`;
}
