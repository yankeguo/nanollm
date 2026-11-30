export type PageKind = "login" | "usage" | "calls" | "detail";

export interface PageData {
  page: PageKind;
  title: string;
  nav: "usage" | "calls" | "";
  usage_url: string;
  calls_url: string;
  login_error?: string;
  filter?: FilterData;
  totals?: UsageTotals;
  chart?: UsageChart;
  calls?: CallsData;
  detail?: DetailData;
}

export interface FilterData {
  action: "/usage" | "/calls";
  range: string;
  range_options: string[];
  range_param: string;
  model: string;
  provider: string;
  api_key: string;
  outcome: string;
  model_options: string[];
  provider_options: string[];
  key_options: string[];
  tz: string;
  tz_explicit: boolean;
  from_local: string;
  to_local: string;
  from_rfc: string;
  to_rfc: string;
}

export interface UsageTotals {
  calls: number;
  input: number;
  output: number;
  cache: number;
  uncached: number;
}

export interface UsageChart {
  labels: string[];
  calls: number[];
  input: number[];
  output: number[];
  cache: number[];
  uncached: number[];
  first_token: number[];
  output_speed: number[];
}

export interface CallRow {
  id: string;
  created_at: string;
  model: string;
  provider: string;
  api_key_name: string;
  input_tokens: number;
  output_tokens: number;
  cache_tokens: number;
  response_mode: string;
  ttfb_ms: number;
  first_token_ms: number;
  output_speed: number;
  http_status: number;
  error: string;
  s3_missing: boolean;
  has_detail: boolean;
  detail_url: string;
}

export interface PagerItem {
  num: number;
  url: string;
  active: boolean;
  gap: boolean;
}

export interface CallsData {
  rows: CallRow[];
  total: number;
  page: number;
  total_pages: number;
  pages: PagerItem[];
  prev: string;
  next: string;
}

export interface CallMetadata extends Omit<CallRow, "has_detail" | "detail_url"> {
  provider_model: string;
  uncached_tokens: number;
  request_bytes: number;
  response_bytes: number;
  file_count: number;
}

export interface CallFile {
  sha256: string;
  name: string;
  mime_type: string;
  size: number;
  kind: "image" | "video" | "audio" | "file";
  url: string;
}

export interface DetailData {
  call: CallMetadata;
  files: CallFile[];
  request_url: string;
  response_url: string;
  back_url: string;
  direct: boolean;
  public_origin: string;
}

export interface DetailBodyResult {
  text: string;
  retried: boolean;
}
