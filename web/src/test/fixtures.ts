import type { CallMetadata, DetailData, FilterData, PageData } from "../types";

export const testFilter: FilterData = {
  action: "/calls",
  range: "7d",
  range_options: ["all", "24h", "7d", "30d", "90d", "custom"],
  range_param: "",
  model: "",
  provider: "",
  api_key: "",
  outcome: "",
  model_options: ["fast", "reasoning"],
  provider_options: ["primary"],
  key_options: ["alice"],
  tz: "UTC",
  tz_explicit: false,
  from_local: "",
  to_local: "",
  from_rfc: "",
  to_rfc: "",
};

export const testCall: CallMetadata = {
  id: "01J4ZQ7K6N4W8F3R2T5Y8M9P0A",
  created_at: "2026-11-30T01:02:03Z",
  model: "fast",
  provider: "primary",
  provider_model: "upstream-fast",
  api_key_name: "alice",
  input_tokens: 10,
  output_tokens: 5,
  cache_tokens: 2,
  uncached_tokens: 8,
  response_mode: "json",
  ttfb_ms: 20,
  first_token_ms: 0,
  output_speed: 0,
  http_status: 200,
  error: "",
  s3_missing: false,
  request_bytes: 100,
  response_bytes: 100,
  file_count: 0,
};

export const testDetail: DetailData = {
  call: testCall,
  files: [],
  request_url: "https://public.example.com/archive/calls/test/request.json?signature=test",
  response_url: "https://public.example.com/archive/calls/test/response.json?signature=test",
  back_url: "/calls",
  direct: true,
  public_origin: "https://public.example.com",
};

export function pageData(page: PageData["page"]): PageData {
  return {
    page,
    title: `nanollm admin — ${page}`,
    nav: page === "usage" ? "usage" : "calls",
    usage_url: "/usage",
    calls_url: "/calls",
  };
}

export function callsPage(): PageData {
  return {
    ...pageData("calls"),
    filter: testFilter,
    calls: {
      rows: [{ ...testCall, has_detail: true, detail_url: `/calls/${testCall.id}` }],
      prev: "",
      next: "",
      total: 1,
      total_pages: 1,
      page: 1,
      page_size: 50,
      max_offset: 10000,
      base_url: "/calls",
    },
  };
}

export function jsonResponse(value: unknown, status = 200): Response {
  return new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
}
