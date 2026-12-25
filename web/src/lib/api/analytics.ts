import type { WebhookStats } from './webhooks';

export type AnalyticsRange = 7 | 30 | 90;

export interface DailyCount {
  date: string;
  count: number;
}

export interface APIUsageDay {
  date: string;
  requests: number;
  errors: number;
}

export interface APIUsageBreakdown {
  key: string;
  label: string;
  requests: number;
}

export interface SiteAnalytics {
  range_days: AnalyticsRange;
  timezone: string;
  generated_at: string;
  content: {
    published: number;
    published_daily: DailyCount[];
  };
  forms: {
    submissions: number;
    spam: number;
    daily: DailyCount[];
  };
  assets: {
    total: number;
    total_bytes: number;
    uploaded: number;
    daily: DailyCount[];
  };
  webhooks: WebhookStats;
  api: {
    requests: number;
    client_errors: number;
    server_errors: number;
    cache_hits: number;
    avg_duration_ms: number;
    daily: APIUsageDay[];
    protocols: APIUsageBreakdown[];
    content_types: APIUsageBreakdown[];
    api_keys: APIUsageBreakdown[];
  };
}
