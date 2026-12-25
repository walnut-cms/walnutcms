export interface Settings {
  site_name?: string;
  registration_enabled?: boolean;
  require_email_verification?: boolean;
  require_admin_approval?: boolean;
  default_user_role?: string;
  allowed_origins?: string[];
  max_upload_size_mb?: number;
  audit_log_retention_days?: number;
  api_usage_retention_days?: number;
  email_outbox_retention_days?: number;
  restrict_users_to_single_site?: boolean;
  session_lifetime_days?: number;
  two_factor_requirement?: TwoFactorRequirement;
  /** Lets people connect AI apps to the instance over MCP. */
  agent_access_enabled?: boolean;
}

export type TwoFactorRequirement = 'off' | 'admins' | 'everyone';

export type SystemUpdatePhase =
  | 'idle'
  | 'checking'
  | 'available'
  | 'downloading'
  | 'backing_up'
  | 'installing'
  | 'restarting'
  | 'planning'
  | 'staging'
  | 'fencing'
  | 'protected'
  | 'activating'
  | 'verifying'
  | 'restore_review'
  | 'complete'
  | 'failed';

export interface SystemUpdateStatus {
  supported: boolean;
  unsupported_reason?: string;
  installation_mode?: string;
  current_version: string;
  action?: 'rollback' | 'upgrade' | 'activate' | 'restore';
  progress_url?: string;
  restore_digest?: string;
  recovery_created_at?: string;
  latest_version?: string;
  update_available: boolean;
  phase: SystemUpdatePhase;
  job_id?: string;
  operation_id?: string;
  message?: string;
  error?: string;
  checked_at?: string;
  published_at?: string;
  release_notes_url?: string;
  estimated_downtime_seconds?: number;
  database_backup_required: boolean;
  started_at?: string;
  completed_at?: string;
  recovery_point_path?: string;
}

export interface RollbackTarget {
  version: string;
  build_commit: string;
  eligible: boolean;
  blocking_reasons: string[];
}

export interface RollbackTargets {
  current_version: string;
  migration_head: number;
  schema_contract: number;
  compatibility_generation: number;
  targets: RollbackTarget[];
  unavailable?: string;
}

export interface PublishedRelease {
  version: string;
  channel: 'stable' | 'beta';
  published_at: string;
  release_notes_url?: string;
}

export interface ReleaseActivationChoice {
  id: string;
  description: string;
  active: boolean;
}

export interface RecoveryPointChoice {
  operation_id: string;
  source_version: string;
  timeline_id: string;
  created_at: string;
  verified_at: string;
  off_host: boolean;
}

export interface ReleaseOptions {
  activations: ReleaseActivationChoice[];
  recovery_points: RecoveryPointChoice[];
}

export interface RollbackPlan {
  action: 'rollback' | 'upgrade' | 'activate' | 'restore';
  feature?: string;
  recovery_point_id?: string;
  recovery_created_at?: string;
  removed_targets?: string[];
  unavailable_features?: string[];
  id: string;
  actor_id: string;
  source_version: string;
  source_commit: string;
  target_version: string;
  target_commit: string;
  target_migration_head: number;
  migration_head: number;
  schema_contract: number;
  compatibility_generation: number;
  estimated_asset_bytes: number;
  expires_at: string;
  digest: string;
}

export type APIMode = 'rest' | 'graphql' | 'both' | 'disabled';

export type APIModeOverride = APIMode | 'inherit';

export interface APIBehavior {
  default_mode: APIMode;
}

export interface SiteAPIBehavior {
  site_id: string;
  api_mode_override?: APIMode | null;
  effective_api_mode: APIMode;
  public_api_base_url: string;
  public_rest_base_url: string;
  public_graphql_url: string;
}

export interface APICachePolicy {
  id: string;
  site_id?: string | null;
  name: string;
  method: 'GET' | 'POST' | '*';
  path_pattern: string;
  graphql_operation_name?: string | null;
  cache_enabled: boolean;
  browser_max_age_seconds: number;
  shared_max_age_seconds: number;
  stale_while_revalidate_seconds: number;
  server_ttl_seconds: number;
  priority: number;
  created_at?: string;
  updated_at?: string;
}

export type APICachePolicyInput = Omit<
  APICachePolicy,
  'id' | 'created_at' | 'updated_at'
>;
