export interface PluginConfigStatus {
  is_configured: boolean;
  missing: string[];
}

export interface PluginSummary {
  id: string;
  name: string;
  description: string;
  kind: 'builtin' | 'sidecar';
  source: string;
  version: string;
  managed: boolean;
  enabled: boolean;
  runtime_state: string;
  health_status: string;
  last_error?: string;
  restart_count: number;
  consecutive_failures: number;
  next_retry_at?: string;
  last_started_at?: string;
  capabilities: string[] | null;
  config_status: PluginConfigStatus;
  /** Built-ins are `not_required`; sidecars run only once `approved`. */
  approval_state: PluginApprovalState;
  // Sidecar-only fields
  site_id?: string;
  publisher?: string;
  lifecycle?: PluginLifecycle;
  requested_permissions?: PluginPermission[] | null;
  granted_permissions?: string[] | null;
  approved_at?: string;
  resources?: PluginResources | null;
  platforms?: string[] | null;
  package_checksum?: string;
  package_size?: number;
  installed_at?: string;
  last_heartbeat_at?: string;
  status_payload?: Record<string, unknown> | null;
  import_job?: PluginImportJobSpec | null;
  active_run?: PluginRunSummary | null;
  /** True while an import job is pending or running, also before a runner
   * has started a run for it. */
  has_active_job?: boolean;
  last_run?: PluginRunSummary | null;
}

export type PluginApprovalState = 'not_required' | 'pending' | 'approved';

/** `job` plugins run once per import job; `service` plugins run while enabled. */
export type PluginLifecycle = '' | 'job' | 'service';

/** A permission a sidecar asks for, described for the approval dialog. */
export interface PluginPermission {
  id: string;
  title: string;
  description: string;
  risk: 'low' | 'medium' | 'high';
}

export interface PluginResources {
  memory_mb?: number;
  /** Job plugins only. */
  timeout_minutes?: number;
}

export type PluginRunStatus =
  | 'assigned'
  | 'running'
  | 'stopping'
  | 'succeeded'
  | 'failed'
  | 'stopped'
  | 'lost';

export interface PluginRunSummary {
  id: string;
  status: PluginRunStatus;
  job_id?: string;
  runner_id: string;
  started_at?: string;
  finished_at?: string;
  exit_code?: number | null;
  error?: string;
  log_tail?: string;
  created_at: string;
}

export interface PluginRunnerIsolation {
  filesystem_fence: boolean;
  landlock_abi: number;
  network_fence: 'deployment' | 'landlock' | 'none';
  process_fence: boolean;
  per_run_limits: boolean;
  secrets_fenced: boolean;
}

export interface PluginRunnerSummary {
  id: string;
  name: string;
  version: string;
  platform: string;
  mode: string;
  isolation: PluginRunnerIsolation;
  memory_mb: number;
  max_runs: number;
  egress: boolean;
  active_runs: number;
  started_at: string;
  last_seen_at: string;
}

/** Something the current plugin runner setup cannot enforce or provide. */
export interface PluginIsolationNotice {
  code: string;
  message: string;
}

export interface PluginRunnerStatus {
  mode: 'embedded' | 'external' | 'disabled';
  configured: boolean;
  online: boolean;
  runners: PluginRunnerSummary[] | null;
  warnings: PluginIsolationNotice[] | null;
  /** The services that run sidecars, where an admin can turn them on and off. */
  services?: {
    enabled: boolean;
    /** Changes the setting on the server, when the dashboard cannot. */
    command?: string;
  };
}

export interface PluginImportJobSpec {
  kind: string;
  title: string;
  description: string;
  file: PluginImportFileSpec;
  options?: PluginImportOptionSpec[];
}

export interface PluginImportFileSpec {
  field: string;
  label: string;
  accept?: string[];
}

export interface PluginImportOptionSpec {
  key: string;
  type: 'text' | 'url' | 'boolean';
  label: string;
  description?: string;
  placeholder?: string;
  required?: boolean;
  default?: string | boolean;
}

export interface PluginDetail extends PluginSummary {
  global_config?: Record<string, unknown>;
  /** The email plugin only: sites that send with their own setup. */
  own_email_sites?: { id: string; name: string }[];
}

export type PluginJobStatus =
  'pending' | 'running' | 'completed' | 'failed' | 'canceled';

export interface PluginJob {
  id: string;
  plugin_id: string;
  site_id: string;
  kind: string;
  status: PluginJobStatus;
  payload: Record<string, unknown>;
  file_name: string;
  file_size: number;
  message?: string;
  /** Runs started for this job (the first run is 1); it fails after three runs end before claiming it. */
  attempts: number;
  created_by?: string;
  started_at?: string;
  finished_at?: string;
  created_at: string;
  updated_at: string;
}
