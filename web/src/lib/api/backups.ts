import type { PluginConfigStatus } from './plugins';

export interface BackupConfig {
  enabled: boolean;
  provider: 'r2' | 's3';
  bucket: string;
  endpoint: string;
  region: string;
  prefix: string;
  schedule_value: number;
  schedule_unit: 'hours' | 'days' | 'weeks' | 'months';
  retention_value: number;
  retention_unit: 'days' | 'weeks' | 'months';
  next_scheduled_at?: string;
  access_key_configured: boolean;
  secret_key_configured: boolean;
  /** Backups are protected by a password that cannot be recovered. */
  encryption_enabled: boolean;
  /** A copy restored onto a new server, waiting to be activated. */
  instance_paused: boolean;
  config_status: PluginConfigStatus;
  last_successful_backup?: BackupRun;
}

export interface BackupRun {
  id: string;
  trigger_source: 'scheduled' | 'manual' | 'pre_restore';
  status: 'pending' | 'running' | 'succeeded' | 'failed' | 'deleted';
  protected: boolean;
  plugin_id: string;
  created_by?: string;
  repository_id: string;
  snapshot_id: string;
  phase: '' | 'database' | 'upload';
  progress_percent: number;
  /** Size of everything the backup holds. */
  total_size_bytes: number;
  /** New data this backup uploaded. */
  stored_size_bytes: number;
  database_size_bytes: number;
  site_count: number;
  asset_count: number;
  /** Local media files that were missing from disk. */
  missing_file_count: number;
  schema_version: number;
  retention_expires_at?: string;
  error_message?: string;
  started_at?: string;
  completed_at?: string;
  created_at: string;
  updated_at: string;
  repository?: BackupRepository;
}

export interface BackupRepository {
  id: string;
  provider: 'r2' | 's3';
  bucket: string;
  endpoint: string;
  region: string;
  prefix: string;
  encrypted: boolean;
  created_at: string;
  updated_at: string;
}

export interface RestoreRun {
  id: string;
  backup_run_id: string;
  status: 'pending' | 'running' | 'succeeded' | 'failed';
  triggered_by?: string;
  pre_restore_backup_id?: string;
  phase: '' | 'download' | 'apply';
  progress_percent: number;
  error_message?: string;
  started_at?: string;
  completed_at?: string;
  created_at: string;
  updated_at: string;
}
