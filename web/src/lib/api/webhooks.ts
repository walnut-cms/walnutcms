export type WebhookStatus = 'active' | 'paused';

export type WebhookPayloadMode = 'full' | 'minimal' | 'custom';

export type WebhookHealthStatus =
  | 'never_used'
  | 'healthy'
  | 'degraded'
  | 'failing';

export type WebhookDeliveryStatus =
  | 'pending'
  | 'processing'
  | 'succeeded'
  | 'failed'
  | 'canceled';

export interface WebhookFilters {
  content_type_keys: string[];
  from_stage_keys: string[];
  to_stage_keys: string[];
  actor_types: string[];
  actor_ids: string[];
  sources: string[];
  asset_mime_types: string[];
}

export interface WebhookPayloadMapping {
  target_path: string;
  kind: 'source' | 'literal';
  source_path?: string;
  literal?: string | number | boolean | null;
}

export interface WebhookHeader {
  name: string;
  value?: string;
  is_secret: boolean;
}

export interface WebhookHealth {
  status: WebhookHealthStatus;
  deliveries_24h: number;
  success_rate: number;
  pending_count: number;
  oldest_pending_at?: string;
  last_success_at?: string;
  last_failure_at?: string;
  consecutive_failures: number;
}

export interface WebhookEndpoint {
  id: string;
  site_id: string;
  name: string;
  description: string;
  url: string;
  status: WebhookStatus;
  api_version: string;
  event_types: string[];
  filters: WebhookFilters;
  payload_mode: WebhookPayloadMode;
  payload_mappings: WebhookPayloadMapping[];
  headers: WebhookHeader[];
  log_retention_days: 7 | 30 | 90;
  previous_secret_expires_at?: string;
  last_success_at?: string;
  last_failure_at?: string;
  health: WebhookHealth;
  created_at: string;
  updated_at: string;
}

export interface WebhookEndpointInput {
  name: string;
  description: string;
  url: string;
  status: WebhookStatus;
  event_types: string[];
  filters: WebhookFilters;
  payload_mode: WebhookPayloadMode;
  payload_mappings: WebhookPayloadMapping[];
  headers: WebhookHeader[];
  log_retention_days: 7 | 30 | 90;
}

export interface WebhookEventDefinition {
  type: string;
  label: string;
  group: string;
  high_volume?: boolean;
  filter_keys: string[];
  source_paths: string[];
}

export interface WebhookMetadata {
  api_version: string;
  events: WebhookEventDefinition[];
  payload_modes: WebhookPayloadMode[];
  retention_choices: Array<7 | 30 | 90>;
  limits: Record<string, number>;
}

export interface WebhookStats {
  active_endpoints: number;
  deliveries_24h: number;
  success_rate: number;
  pending_count: number;
}

export interface WebhookSecretResponse {
  signing_secret: string;
  rotated_at?: string;
  previous_secret_valid_until?: string;
}

export interface WebhookCreateResponse {
  endpoint: WebhookEndpoint;
  signing_secret: string;
}

export interface WebhookDelivery {
  id: string;
  event_id: string;
  event_type: string;
  generation: number;
  status: WebhookDeliveryStatus;
  test: boolean;
  attempt_count: number;
  next_attempt_at: string;
  last_http_status?: number;
  last_duration_ms?: number;
  last_error_code?: string;
  last_error_message?: string;
  succeeded_at?: string;
  failed_at?: string;
  created_at: string;
}

export interface WebhookAttempt {
  id: string;
  attempt_number: number;
  target_url: string;
  started_at: string;
  finished_at: string;
  http_status?: number;
  duration_ms: number;
  error_code?: string;
  error_message?: string;
  request_headers?: Record<string, unknown>;
  request_body_preview?: string;
  request_body_sha256: string;
  request_body_truncated: boolean;
  response_headers?: Record<string, unknown>;
  response_body_preview?: string;
  response_body_truncated: boolean;
}

export interface WebhookDeliveryDetail extends WebhookDelivery {
  target_url: string;
  prepared_payload?: Record<string, unknown>;
  payload_redacted: boolean;
  attempts: WebhookAttempt[];
}
