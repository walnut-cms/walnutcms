-- Hand-written: GORM cannot declare extensions and Atlas Community does not
-- diff them (see scripts/atlas_dev.sh). The trigram indexes below need pg_trgm.
CREATE EXTENSION IF NOT EXISTS pg_trgm;
-- create "agent_authorizations" table
CREATE TABLE "agent_authorizations" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "client_id" text NOT NULL,
  "client_name" text NOT NULL DEFAULT '',
  "client_uri" text NOT NULL DEFAULT '',
  "redirect_uri" text NOT NULL,
  "state" text NOT NULL DEFAULT '',
  "code_challenge" text NOT NULL,
  "resource" text NOT NULL,
  "requested_scopes" jsonb NOT NULL DEFAULT '[]',
  "user_id" uuid NULL,
  "grant_id" uuid NULL,
  "code_hash" character(64) NULL,
  "decided_at" timestamptz NULL,
  "consumed_at" timestamptz NULL,
  "expires_at" timestamptz NOT NULL,
  "created_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("id")
);
-- create index "idx_agent_authorizations_code" to table: "agent_authorizations"
CREATE UNIQUE INDEX "idx_agent_authorizations_code" ON "agent_authorizations" ("code_hash");
-- create index "idx_agent_authorizations_expiry" to table: "agent_authorizations"
CREATE INDEX "idx_agent_authorizations_expiry" ON "agent_authorizations" ("expires_at");
-- create index "idx_agent_authorizations_grant" to table: "agent_authorizations"
CREATE INDEX "idx_agent_authorizations_grant" ON "agent_authorizations" ("grant_id");
-- create index "idx_agent_authorizations_user" to table: "agent_authorizations"
CREATE INDEX "idx_agent_authorizations_user" ON "agent_authorizations" ("user_id");
-- create "agent_grant_sites" table
CREATE TABLE "agent_grant_sites" (
  "grant_id" uuid NOT NULL,
  "site_id" text NOT NULL,
  "scopes" jsonb NOT NULL DEFAULT '[]',
  PRIMARY KEY ("grant_id", "site_id")
);
-- create index "idx_agent_grant_sites_site" to table: "agent_grant_sites"
CREATE INDEX "idx_agent_grant_sites_site" ON "agent_grant_sites" ("site_id");
-- create "agent_grants" table
CREATE TABLE "agent_grants" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "user_id" uuid NOT NULL,
  "client_id" text NOT NULL,
  "client_name" text NOT NULL DEFAULT '',
  "client_uri" text NOT NULL DEFAULT '',
  "scopes" jsonb NOT NULL DEFAULT '[]',
  "credentials_fingerprint" character(64) NOT NULL,
  "expires_at" timestamptz NOT NULL,
  "last_used_at" timestamptz NULL,
  "revoked_at" timestamptz NULL,
  "revoked_reason" text NOT NULL DEFAULT '',
  "created_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("id")
);
-- create index "idx_agent_grants_client" to table: "agent_grants"
CREATE INDEX "idx_agent_grants_client" ON "agent_grants" ("client_id");
-- create index "idx_agent_grants_expiry" to table: "agent_grants"
CREATE INDEX "idx_agent_grants_expiry" ON "agent_grants" ("expires_at");
-- create index "idx_agent_grants_revoked" to table: "agent_grants"
CREATE INDEX "idx_agent_grants_revoked" ON "agent_grants" ("revoked_at");
-- create index "idx_agent_grants_user" to table: "agent_grants"
CREATE INDEX "idx_agent_grants_user" ON "agent_grants" ("user_id");
-- create "agent_idempotency_keys" table
CREATE TABLE "agent_idempotency_keys" (
  "grant_id" uuid NOT NULL,
  "key" character varying(128) NOT NULL,
  "tool" text NOT NULL,
  "site_id" text NOT NULL,
  "request_hash" character(64) NOT NULL,
  "result" text NOT NULL DEFAULT '',
  "completed_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("grant_id", "key")
);
-- create index "idx_agent_idempotency_keys_created" to table: "agent_idempotency_keys"
CREATE INDEX "idx_agent_idempotency_keys_created" ON "agent_idempotency_keys" ("created_at");
-- create "agent_tokens" table
CREATE TABLE "agent_tokens" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "grant_id" uuid NOT NULL,
  "kind" text NOT NULL,
  "token_hash" character(64) NOT NULL,
  "expires_at" timestamptz NOT NULL,
  "used_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_agent_tokens_kind" CHECK (kind = ANY (ARRAY['access'::text, 'refresh'::text]))
);
-- create index "idx_agent_tokens_expiry" to table: "agent_tokens"
CREATE INDEX "idx_agent_tokens_expiry" ON "agent_tokens" ("expires_at");
-- create index "idx_agent_tokens_grant" to table: "agent_tokens"
CREATE INDEX "idx_agent_tokens_grant" ON "agent_tokens" ("grant_id");
-- create index "idx_agent_tokens_hash" to table: "agent_tokens"
CREATE UNIQUE INDEX "idx_agent_tokens_hash" ON "agent_tokens" ("token_hash");
-- create "api_cache_policies" table
CREATE TABLE "api_cache_policies" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "site_id" text NULL,
  "name" text NOT NULL,
  "method" text NOT NULL DEFAULT 'GET',
  "path_pattern" text NOT NULL DEFAULT '*',
  "graphql_operation_name" text NULL,
  "cache_enabled" boolean NOT NULL,
  "browser_max_age_seconds" bigint NOT NULL,
  "shared_max_age_seconds" bigint NOT NULL,
  "stale_while_revalidate_seconds" bigint NOT NULL,
  "server_ttl_seconds" bigint NOT NULL,
  "priority" bigint NOT NULL DEFAULT 0,
  "updated_by" uuid NULL,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_api_cache_policies_browser_age" CHECK (browser_max_age_seconds >= 0),
  CONSTRAINT "chk_api_cache_policies_method" CHECK (method = ANY (ARRAY['GET'::text, 'POST'::text, '*'::text])),
  CONSTRAINT "chk_api_cache_policies_server_ttl" CHECK (server_ttl_seconds >= 0),
  CONSTRAINT "chk_api_cache_policies_shared_age" CHECK (shared_max_age_seconds >= 0),
  CONSTRAINT "chk_api_cache_policies_stale_age" CHECK (stale_while_revalidate_seconds >= 0)
);
-- create index "idx_api_cache_policies_lookup" to table: "api_cache_policies"
CREATE INDEX "idx_api_cache_policies_lookup" ON "api_cache_policies" ("site_id", "method", "path_pattern", "graphql_operation_name", "priority" DESC);
-- create "api_usage_hourly" table
CREATE TABLE "api_usage_hourly" (
  "site_id" text NOT NULL,
  "hour" timestamptz NOT NULL,
  "protocol" character varying(8) NOT NULL,
  "type_key" text NOT NULL DEFAULT '',
  "api_key_id" character varying(36) NOT NULL DEFAULT '',
  "status_class" smallint NOT NULL,
  "requests" bigint NOT NULL DEFAULT 0,
  "cache_hits" bigint NOT NULL DEFAULT 0,
  "duration_ms" bigint NOT NULL DEFAULT 0,
  PRIMARY KEY ("site_id", "hour", "protocol", "type_key", "api_key_id", "status_class"),
  CONSTRAINT "chk_api_usage_hourly_cache_hits" CHECK (cache_hits >= 0),
  CONSTRAINT "chk_api_usage_hourly_duration_ms" CHECK (duration_ms >= 0),
  CONSTRAINT "chk_api_usage_hourly_protocol" CHECK ((protocol)::text = ANY ((ARRAY['rest'::character varying, 'graphql'::character varying])::text[])),
  CONSTRAINT "chk_api_usage_hourly_requests" CHECK (requests >= 0),
  CONSTRAINT "chk_api_usage_hourly_status_class" CHECK ((status_class >= 1) AND (status_class <= 5))
);
-- create index "idx_api_usage_hourly_hour" to table: "api_usage_hourly"
CREATE INDEX "idx_api_usage_hourly_hour" ON "api_usage_hourly" ("hour");
-- create "asset_folders" table
CREATE TABLE "asset_folders" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "site_id" text NOT NULL,
  "name" text NOT NULL,
  "parent_id" uuid NULL,
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "fk_asset_folders_parent" FOREIGN KEY ("parent_id") REFERENCES "asset_folders" ("id") ON UPDATE NO ACTION ON DELETE NO ACTION
);
-- create index "idx_asset_folders_site" to table: "asset_folders"
CREATE INDEX "idx_asset_folders_site" ON "asset_folders" ("site_id", "parent_id");
-- create "asset_translations" table
CREATE TABLE "asset_translations" (
  "asset_id" uuid NOT NULL,
  "locale_code" text NOT NULL,
  "site_id" text NOT NULL,
  "alt_text" text NOT NULL DEFAULT '',
  "caption" text NOT NULL DEFAULT '',
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("asset_id", "locale_code")
);
-- create index "idx_asset_translations_site_id" to table: "asset_translations"
CREATE INDEX "idx_asset_translations_site_id" ON "asset_translations" ("site_id");
-- create "asset_variants" table
CREATE TABLE "asset_variants" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "site_id" text NOT NULL,
  "asset_id" uuid NOT NULL,
  "name" character varying(64) NOT NULL,
  "kind" character varying(32) NOT NULL,
  "status" character varying(16) NOT NULL DEFAULT 'pending',
  "storage_key" text NOT NULL DEFAULT '',
  "storage_provider" character varying(16) NOT NULL DEFAULT 'r2',
  "url" text NOT NULL DEFAULT '',
  "mime_type" text NOT NULL DEFAULT '',
  "size_bytes" bigint NOT NULL DEFAULT 0,
  "width" bigint NOT NULL DEFAULT 0,
  "height" bigint NOT NULL DEFAULT 0,
  "transform" jsonb NOT NULL DEFAULT '{}',
  "attempts" bigint NOT NULL DEFAULT 0,
  "last_error" text NOT NULL DEFAULT '',
  "next_retry_at" timestamptz NULL,
  "deletion_pending" boolean NOT NULL DEFAULT false,
  "deletion_attempts" bigint NOT NULL DEFAULT 0,
  "deletion_last_error" text NOT NULL DEFAULT '',
  "deletion_requested_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_asset_variant_deletion_attempts" CHECK (deletion_attempts >= 0),
  CONSTRAINT "chk_asset_variants_attempts" CHECK (attempts >= 0),
  CONSTRAINT "chk_asset_variants_height" CHECK (height >= 0),
  CONSTRAINT "chk_asset_variants_kind" CHECK ((kind)::text = ANY ((ARRAY['custom'::character varying, 'admin_thumbnail'::character varying])::text[])),
  CONSTRAINT "chk_asset_variants_name" CHECK ((name)::text ~ '^[a-z0-9]+(-[a-z0-9]+)*$'::text),
  CONSTRAINT "chk_asset_variants_size" CHECK (size_bytes >= 0),
  CONSTRAINT "chk_asset_variants_status" CHECK ((status)::text = ANY ((ARRAY['pending'::character varying, 'ready'::character varying, 'failed'::character varying])::text[])),
  CONSTRAINT "chk_asset_variants_storage_provider" CHECK ((storage_provider)::text = ANY ((ARRAY['r2'::character varying, 's3'::character varying, 'local'::character varying])::text[])),
  CONSTRAINT "chk_asset_variants_width" CHECK (width >= 0)
);
-- create index "idx_asset_variant_deletion_queue" to table: "asset_variants"
CREATE INDEX "idx_asset_variant_deletion_queue" ON "asset_variants" ("deletion_pending", "deletion_requested_at");
-- create index "idx_asset_variants_asset" to table: "asset_variants"
CREATE INDEX "idx_asset_variants_asset" ON "asset_variants" ("asset_id");
-- create index "idx_asset_variants_job_name" to table: "asset_variants"
CREATE UNIQUE INDEX "idx_asset_variants_job_name" ON "asset_variants" ("asset_id", "kind", "name") WHERE ((deletion_pending = false) AND ((status)::text <> 'ready'::text));
-- create index "idx_asset_variants_ready_name" to table: "asset_variants"
CREATE UNIQUE INDEX "idx_asset_variants_ready_name" ON "asset_variants" ("asset_id", "kind", "name") WHERE ((deletion_pending = false) AND ((status)::text = 'ready'::text));
-- create index "idx_asset_variants_retry" to table: "asset_variants"
CREATE INDEX "idx_asset_variants_retry" ON "asset_variants" ("status", "next_retry_at");
-- create index "idx_asset_variants_site" to table: "asset_variants"
CREATE INDEX "idx_asset_variants_site" ON "asset_variants" ("site_id");
-- create "assets" table
CREATE TABLE "assets" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "site_id" text NOT NULL,
  "filename" text NOT NULL,
  "storage_key" text NOT NULL,
  "storage_provider" character varying(16) NOT NULL DEFAULT 'r2',
  "url" text NOT NULL,
  "mime_type" text NOT NULL,
  "size_bytes" bigint NOT NULL,
  "width" bigint NULL,
  "height" bigint NULL,
  "is_animated" boolean NOT NULL DEFAULT false,
  "alt_text" text NOT NULL DEFAULT '',
  "caption" text NOT NULL DEFAULT '',
  "uploaded_by" text NOT NULL DEFAULT '',
  "uploader_id" uuid NULL,
  "folder_id" uuid NULL,
  "created_at" timestamptz NOT NULL,
  "deletion_pending" boolean NOT NULL DEFAULT false,
  "deletion_attempts" bigint NOT NULL DEFAULT 0,
  "deletion_last_error" text NOT NULL DEFAULT '',
  "deletion_requested_at" timestamptz NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_assets_deletion_attempts" CHECK (deletion_attempts >= 0),
  CONSTRAINT "chk_assets_storage_provider" CHECK ((storage_provider)::text = ANY ((ARRAY['r2'::character varying, 's3'::character varying, 'local'::character varying])::text[]))
);
-- create index "idx_assets_deletion_queue" to table: "assets"
CREATE INDEX "idx_assets_deletion_queue" ON "assets" ("deletion_pending", "deletion_requested_at");
-- create index "idx_assets_folder" to table: "assets"
CREATE INDEX "idx_assets_folder" ON "assets" ("folder_id");
-- create index "idx_assets_site" to table: "assets"
CREATE INDEX "idx_assets_site" ON "assets" ("site_id", "created_at" DESC);
-- create index "idx_assets_uploader" to table: "assets"
CREATE INDEX "idx_assets_uploader" ON "assets" ("uploader_id");
-- create "audit_logs" table
CREATE TABLE "audit_logs" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "user_id" uuid NULL,
  "action" text NOT NULL,
  "entity_type" text NOT NULL,
  "entity_id" text NOT NULL DEFAULT '',
  "site_id" text NULL,
  "old_values" jsonb NULL,
  "new_values" jsonb NULL,
  "ip_address" text NOT NULL DEFAULT '',
  "user_agent" text NOT NULL DEFAULT '',
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_audit_logs_created" to table: "audit_logs"
CREATE INDEX "idx_audit_logs_created" ON "audit_logs" ("created_at" DESC);
-- create index "idx_audit_logs_entity" to table: "audit_logs"
CREATE INDEX "idx_audit_logs_entity" ON "audit_logs" ("entity_type", "entity_id");
-- create index "idx_audit_logs_site" to table: "audit_logs"
CREATE INDEX "idx_audit_logs_site" ON "audit_logs" ("site_id", "created_at" DESC);
-- create index "idx_audit_logs_user" to table: "audit_logs"
CREATE INDEX "idx_audit_logs_user" ON "audit_logs" ("user_id");
-- create "backup_repositories" table
CREATE TABLE "backup_repositories" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "provider" character varying(16) NOT NULL,
  "bucket" text NOT NULL,
  "endpoint" text NOT NULL,
  "region" text NOT NULL DEFAULT '',
  "prefix" text NOT NULL,
  "access_key_encrypted" text NOT NULL,
  "secret_key_encrypted" text NOT NULL,
  "password_encrypted" text NOT NULL DEFAULT '',
  "password_change_pending" boolean NOT NULL DEFAULT false,
  "pending_password_encrypted" text NOT NULL DEFAULT '',
  "initialized_at" timestamptz NULL,
  "lock_host" text NOT NULL DEFAULT '',
  "prune_requested_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_backup_repositories_provider" CHECK ((provider)::text = ANY ((ARRAY['r2'::character varying, 's3'::character varying])::text[]))
);
-- create index "idx_backup_repositories_location" to table: "backup_repositories"
CREATE UNIQUE INDEX "idx_backup_repositories_location" ON "backup_repositories" ("provider", "endpoint", "bucket", "prefix");
-- create "backup_runs" table
CREATE TABLE "backup_runs" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "trigger_source" text NOT NULL,
  "status" text NOT NULL,
  "protected" boolean NOT NULL DEFAULT false,
  "plugin_id" text NOT NULL,
  "created_by" uuid NULL,
  "repository_id" uuid NOT NULL,
  "snapshot_id" character varying(64) NOT NULL DEFAULT '',
  "phase" character varying(16) NOT NULL DEFAULT '',
  "progress_percent" bigint NOT NULL DEFAULT 0,
  "total_size_bytes" bigint NOT NULL DEFAULT 0,
  "stored_size_bytes" bigint NOT NULL DEFAULT 0,
  "database_size_bytes" bigint NOT NULL DEFAULT 0,
  "site_count" bigint NOT NULL DEFAULT 0,
  "asset_count" bigint NOT NULL DEFAULT 0,
  "missing_file_count" bigint NOT NULL DEFAULT 0,
  "schema_version" bigint NOT NULL DEFAULT 0,
  "retention_expires_at" timestamptz NULL,
  "error_message" text NULL,
  "locked_by" text NOT NULL DEFAULT '',
  "locked_until" timestamptz NULL,
  "started_at" timestamptz NULL,
  "completed_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_backup_runs_status" CHECK (status = ANY (ARRAY['pending'::text, 'running'::text, 'succeeded'::text, 'failed'::text, 'deleted'::text])),
  CONSTRAINT "chk_backup_runs_trigger" CHECK (trigger_source = ANY (ARRAY['scheduled'::text, 'manual'::text, 'pre_restore'::text]))
);
-- create index "idx_backup_runs_claim" to table: "backup_runs"
CREATE INDEX "idx_backup_runs_claim" ON "backup_runs" ("status", "locked_by", "locked_until");
-- create index "idx_backup_runs_created_at" to table: "backup_runs"
CREATE INDEX "idx_backup_runs_created_at" ON "backup_runs" ("created_at" DESC);
-- create index "idx_backup_runs_repository" to table: "backup_runs"
CREATE INDEX "idx_backup_runs_repository" ON "backup_runs" ("repository_id");
-- create index "idx_backup_runs_retention" to table: "backup_runs"
CREATE INDEX "idx_backup_runs_retention" ON "backup_runs" ("retention_expires_at");
-- create "content_entries" table
CREATE TABLE "content_entries" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "site_id" text NOT NULL,
  "content_type_id" uuid NOT NULL,
  "locale_code" text NOT NULL,
  "translation_group_id" uuid NOT NULL,
  "slug" text NOT NULL,
  "published_slug" text NULL,
  "display_title" text NOT NULL DEFAULT '',
  "current_stage_key" text NOT NULL DEFAULT 'draft',
  "draft_version_id" uuid NULL,
  "published_version_id" uuid NULL,
  "scheduled_version_id" uuid NULL,
  "published_at" timestamptz NULL,
  "first_published_at" timestamptz NULL,
  "last_published_at" timestamptz NULL,
  "scheduled_at" timestamptz NULL,
  "is_archived" boolean NOT NULL DEFAULT false,
  "archived_at" timestamptz NULL,
  "author_id" uuid NULL,
  "created_by" uuid NULL,
  "updated_by" uuid NULL,
  "reviewed_by" uuid NULL,
  "reviewed_at" timestamptz NULL,
  "version_sequence" bigint NOT NULL DEFAULT 0,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_content_entries_author" to table: "content_entries"
CREATE INDEX "idx_content_entries_author" ON "content_entries" ("site_id", "content_type_id", "author_id");
-- create index "idx_content_entries_draft_version" to table: "content_entries"
CREATE INDEX "idx_content_entries_draft_version" ON "content_entries" ("draft_version_id");
-- create index "idx_content_entries_editor" to table: "content_entries"
CREATE INDEX "idx_content_entries_editor" ON "content_entries" ("updated_by", "updated_at" DESC);
-- create index "idx_content_entries_group_locale" to table: "content_entries"
CREATE UNIQUE INDEX "idx_content_entries_group_locale" ON "content_entries" ("translation_group_id", "locale_code");
-- create index "idx_content_entries_list" to table: "content_entries"
CREATE INDEX "idx_content_entries_list" ON "content_entries" ("site_id", "content_type_id", "is_archived", "updated_at" DESC, "id" DESC, "locale_code");
-- create index "idx_content_entries_published" to table: "content_entries"
CREATE INDEX "idx_content_entries_published" ON "content_entries" ("site_id", "content_type_id", "published_at" DESC, "locale_code") WHERE ((published_version_id IS NOT NULL) AND (is_archived = false));
-- create index "idx_content_entries_published_version" to table: "content_entries"
CREATE INDEX "idx_content_entries_published_version" ON "content_entries" ("published_version_id") WHERE (published_version_id IS NOT NULL);
-- create index "idx_content_entries_recent" to table: "content_entries"
CREATE INDEX "idx_content_entries_recent" ON "content_entries" ("site_id", "is_archived", "updated_at" DESC, "id" DESC);
-- create index "idx_content_entries_scheduled" to table: "content_entries"
CREATE INDEX "idx_content_entries_scheduled" ON "content_entries" ("scheduled_at", "id") WHERE (scheduled_version_id IS NOT NULL);
-- create index "idx_content_entries_scheduled_version" to table: "content_entries"
CREATE INDEX "idx_content_entries_scheduled_version" ON "content_entries" ("scheduled_version_id") WHERE (scheduled_version_id IS NOT NULL);
-- create index "idx_content_entries_site_type_published_slug" to table: "content_entries"
CREATE UNIQUE INDEX "idx_content_entries_site_type_published_slug" ON "content_entries" ("site_id", "content_type_id", "published_slug", "locale_code") WHERE (published_slug IS NOT NULL);
-- create index "idx_content_entries_site_type_slug" to table: "content_entries"
CREATE UNIQUE INDEX "idx_content_entries_site_type_slug" ON "content_entries" ("site_id", "content_type_id", "slug", "locale_code");
-- create index "idx_content_entries_slug_trgm" to table: "content_entries"
CREATE INDEX "idx_content_entries_slug_trgm" ON "content_entries" USING GIN ("slug" gin_trgm_ops);
-- create index "idx_content_entries_stage" to table: "content_entries"
CREATE INDEX "idx_content_entries_stage" ON "content_entries" ("site_id", "current_stage_key", "is_archived");
-- create index "idx_content_entries_title_trgm" to table: "content_entries"
CREATE INDEX "idx_content_entries_title_trgm" ON "content_entries" USING GIN ("display_title" gin_trgm_ops);
-- create index "idx_content_entries_type_stage" to table: "content_entries"
CREATE INDEX "idx_content_entries_type_stage" ON "content_entries" ("site_id", "content_type_id", "is_archived", "current_stage_key");
-- create "content_preview_tokens" table
CREATE TABLE "content_preview_tokens" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "site_id" text NOT NULL,
  "content_entry_id" uuid NOT NULL,
  "token_hash" text NOT NULL,
  "created_by" uuid NOT NULL,
  "expires_at" timestamptz NOT NULL,
  "last_used_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_content_preview_tokens_content_entry_id" to table: "content_preview_tokens"
CREATE INDEX "idx_content_preview_tokens_content_entry_id" ON "content_preview_tokens" ("content_entry_id");
-- create index "idx_content_preview_tokens_created_by" to table: "content_preview_tokens"
CREATE INDEX "idx_content_preview_tokens_created_by" ON "content_preview_tokens" ("created_by");
-- create index "idx_content_preview_tokens_expires_at" to table: "content_preview_tokens"
CREATE INDEX "idx_content_preview_tokens_expires_at" ON "content_preview_tokens" ("expires_at");
-- create index "idx_content_preview_tokens_site_id" to table: "content_preview_tokens"
CREATE INDEX "idx_content_preview_tokens_site_id" ON "content_preview_tokens" ("site_id");
-- create index "idx_content_preview_tokens_token_hash" to table: "content_preview_tokens"
CREATE UNIQUE INDEX "idx_content_preview_tokens_token_hash" ON "content_preview_tokens" ("token_hash");
-- create "content_slug_history" table
CREATE TABLE "content_slug_history" (
  "content_type_id" uuid NOT NULL,
  "slug" text NOT NULL,
  "content_entry_id" uuid NOT NULL,
  "retired_at" timestamptz NOT NULL,
  PRIMARY KEY ("content_type_id", "slug", "content_entry_id")
);
-- create index "idx_content_slug_history_entry" to table: "content_slug_history"
CREATE INDEX "idx_content_slug_history_entry" ON "content_slug_history" ("content_entry_id");
-- create "content_translation_groups" table
CREATE TABLE "content_translation_groups" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "site_id" text NOT NULL,
  "content_type_id" uuid NOT NULL,
  "is_single" boolean NOT NULL DEFAULT false,
  "shared_document" jsonb NOT NULL DEFAULT '{}',
  "shared_updated_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_content_translation_groups_content_type_id" to table: "content_translation_groups"
CREATE INDEX "idx_content_translation_groups_content_type_id" ON "content_translation_groups" ("content_type_id");
-- create index "idx_content_translation_groups_id_type" to table: "content_translation_groups"
CREATE UNIQUE INDEX "idx_content_translation_groups_id_type" ON "content_translation_groups" ("id", "content_type_id");
-- create index "idx_content_translation_groups_single" to table: "content_translation_groups"
CREATE UNIQUE INDEX "idx_content_translation_groups_single" ON "content_translation_groups" ("content_type_id") WHERE is_single;
-- create index "idx_content_translation_groups_site_id" to table: "content_translation_groups"
CREATE INDEX "idx_content_translation_groups_site_id" ON "content_translation_groups" ("site_id");
-- create "content_type_taxonomies" table
CREATE TABLE "content_type_taxonomies" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "content_type_id" uuid NOT NULL,
  "taxonomy_definition_id" uuid NOT NULL,
  "is_required" boolean NOT NULL DEFAULT false,
  "is_multiple" boolean NOT NULL,
  "position" bigint NOT NULL DEFAULT 0,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_content_type_taxonomies_type" to table: "content_type_taxonomies"
CREATE INDEX "idx_content_type_taxonomies_type" ON "content_type_taxonomies" ("content_type_id", "position");
-- create index "idx_content_type_taxonomies_type_taxonomy" to table: "content_type_taxonomies"
CREATE UNIQUE INDEX "idx_content_type_taxonomies_type_taxonomy" ON "content_type_taxonomies" ("content_type_id", "taxonomy_definition_id");
-- create "content_types" table
CREATE TABLE "content_types" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "site_id" text NOT NULL,
  "workflow_definition_id" uuid NULL,
  "key" text NOT NULL,
  "name" text NOT NULL,
  "description" text NOT NULL DEFAULT '',
  "schema" jsonb NOT NULL DEFAULT '{"fields": []}',
  "title_field" text NOT NULL DEFAULT 'title',
  "slug_field" text NOT NULL DEFAULT 'title',
  "is_public" boolean NOT NULL,
  "is_system" boolean NOT NULL DEFAULT false,
  "is_localized" boolean NOT NULL DEFAULT false,
  "is_single" boolean NOT NULL DEFAULT false,
  "bylines_enabled" boolean NOT NULL DEFAULT false,
  "preview_path" text NOT NULL DEFAULT '',
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_content_types_id_single" to table: "content_types"
CREATE UNIQUE INDEX "idx_content_types_id_single" ON "content_types" ("id", "is_single");
-- create index "idx_content_types_site_key" to table: "content_types"
CREATE UNIQUE INDEX "idx_content_types_site_key" ON "content_types" ("site_id", "key");
-- create "content_version_assets" table
CREATE TABLE "content_version_assets" (
  "content_version_id" uuid NOT NULL,
  "asset_id" uuid NOT NULL,
  PRIMARY KEY ("content_version_id", "asset_id")
);
-- create index "idx_content_version_assets_asset" to table: "content_version_assets"
CREATE INDEX "idx_content_version_assets_asset" ON "content_version_assets" ("asset_id");
-- create "content_version_references" table
CREATE TABLE "content_version_references" (
  "content_version_id" uuid NOT NULL,
  "content_entry_id" uuid NOT NULL,
  PRIMARY KEY ("content_version_id", "content_entry_id")
);
-- create index "idx_content_version_references_entry" to table: "content_version_references"
CREATE INDEX "idx_content_version_references_entry" ON "content_version_references" ("content_entry_id");
-- create "content_version_terms" table
CREATE TABLE "content_version_terms" (
  "content_version_id" uuid NOT NULL,
  "taxonomy_definition_id" uuid NOT NULL,
  "taxonomy_term_id" uuid NOT NULL,
  PRIMARY KEY ("content_version_id", "taxonomy_term_id")
);
-- create index "idx_content_version_terms_taxonomy" to table: "content_version_terms"
CREATE INDEX "idx_content_version_terms_taxonomy" ON "content_version_terms" ("taxonomy_definition_id");
-- create index "idx_content_version_terms_term" to table: "content_version_terms"
CREATE INDEX "idx_content_version_terms_term" ON "content_version_terms" ("taxonomy_term_id");
-- create "content_versions" table
CREATE TABLE "content_versions" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "site_id" text NOT NULL,
  "content_entry_id" uuid NOT NULL,
  "version_number" bigint NOT NULL,
  "transition_kind" text NOT NULL DEFAULT 'save',
  "stage_key" text NOT NULL,
  "document" jsonb NOT NULL DEFAULT '{}',
  "taxonomy_snapshot" jsonb NOT NULL DEFAULT '{}',
  "author_id" uuid NULL,
  "show_author" boolean NOT NULL,
  "published_at" timestamptz NULL,
  "created_by" uuid NULL,
  "created_via" text NOT NULL DEFAULT '',
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_content_versions_entry_version" to table: "content_versions"
CREATE UNIQUE INDEX "idx_content_versions_entry_version" ON "content_versions" ("content_entry_id", "version_number");
-- create index "idx_content_versions_site_id" to table: "content_versions"
CREATE INDEX "idx_content_versions_site_id" ON "content_versions" ("site_id");
-- create "device_proof_replays" table
CREATE TABLE "device_proof_replays" (
  "session_id" uuid NOT NULL,
  "proof_digest" bytea NOT NULL,
  "expires_at" timestamptz NOT NULL,
  PRIMARY KEY ("session_id", "proof_digest")
);
-- create index "idx_device_proof_replays_expiry" to table: "device_proof_replays"
CREATE INDEX "idx_device_proof_replays_expiry" ON "device_proof_replays" ("expires_at");
-- create "email_outbox_messages" table
CREATE TABLE "email_outbox_messages" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "user_id" uuid NOT NULL,
  "kind" character varying(32) NOT NULL,
  "recipient" text NOT NULL,
  "subject" text NOT NULL,
  "body" text NOT NULL DEFAULT '',
  "status" character varying(16) NOT NULL DEFAULT 'pending',
  "attempts" bigint NOT NULL DEFAULT 0,
  "next_attempt_at" timestamptz NOT NULL DEFAULT now(),
  "locked_by" character varying(64) NOT NULL DEFAULT '',
  "locked_until" timestamptz NULL,
  "expires_at" timestamptz NOT NULL,
  "last_error" text NOT NULL DEFAULT '',
  "finished_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_email_outbox_attempts" CHECK (attempts >= 0),
  CONSTRAINT "chk_email_outbox_kind" CHECK ((kind)::text = ANY ((ARRAY['password_reset'::character varying, 'email_verification'::character varying, 'account_approved'::character varying])::text[])),
  CONSTRAINT "chk_email_outbox_status" CHECK ((status)::text = ANY ((ARRAY['pending'::character varying, 'sending'::character varying, 'sent'::character varying, 'failed'::character varying])::text[]))
);
-- create index "idx_email_outbox_due" to table: "email_outbox_messages"
CREATE INDEX "idx_email_outbox_due" ON "email_outbox_messages" ("status", "next_attempt_at");
-- create index "idx_email_outbox_finished" to table: "email_outbox_messages"
CREATE INDEX "idx_email_outbox_finished" ON "email_outbox_messages" ("finished_at");
-- create index "idx_email_outbox_user_kind" to table: "email_outbox_messages"
CREATE INDEX "idx_email_outbox_user_kind" ON "email_outbox_messages" ("user_id", "kind", "created_at" DESC);
-- create "email_verification_tokens" table
CREATE TABLE "email_verification_tokens" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "user_id" uuid NOT NULL,
  "token_hash" text NOT NULL,
  "expires_at" timestamptz NOT NULL,
  "used_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_email_verification_tokens_token_hash" to table: "email_verification_tokens"
CREATE UNIQUE INDEX "idx_email_verification_tokens_token_hash" ON "email_verification_tokens" ("token_hash");
-- create index "idx_email_verification_tokens_user" to table: "email_verification_tokens"
CREATE INDEX "idx_email_verification_tokens_user" ON "email_verification_tokens" ("user_id");
-- create "form_responses" table
CREATE TABLE "form_responses" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "form_id" uuid NOT NULL,
  "site_id" text NOT NULL,
  "payload" jsonb NOT NULL,
  "meta" jsonb NOT NULL DEFAULT '{}',
  "is_spam" boolean NOT NULL DEFAULT false,
  "submitted_at" timestamptz NOT NULL,
  "read_at" timestamptz NULL,
  "locale_code" text NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_form_responses_form_submitted" to table: "form_responses"
CREATE INDEX "idx_form_responses_form_submitted" ON "form_responses" ("form_id", "submitted_at" DESC);
-- create index "idx_form_responses_form_unread" to table: "form_responses"
CREATE INDEX "idx_form_responses_form_unread" ON "form_responses" ("form_id", "submitted_at" DESC) WHERE (read_at IS NULL);
-- create index "idx_form_responses_site_submitted" to table: "form_responses"
CREATE INDEX "idx_form_responses_site_submitted" ON "form_responses" ("site_id", "submitted_at" DESC);
-- create index "idx_form_responses_spam_submitted" to table: "form_responses"
CREATE INDEX "idx_form_responses_spam_submitted" ON "form_responses" ("is_spam", "submitted_at");
-- create "form_translations" table
CREATE TABLE "form_translations" (
  "form_id" uuid NOT NULL,
  "locale_code" text NOT NULL,
  "site_id" text NOT NULL,
  "content" jsonb NOT NULL DEFAULT '{}',
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("form_id", "locale_code")
);
-- create index "idx_form_translations_site_id" to table: "form_translations"
CREATE INDEX "idx_form_translations_site_id" ON "form_translations" ("site_id");
-- create "forms" table
CREATE TABLE "forms" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "site_id" text NOT NULL,
  "name" text NOT NULL,
  "slug" text NOT NULL,
  "description" text NOT NULL DEFAULT '',
  "is_active" boolean NOT NULL,
  "schema" jsonb NOT NULL DEFAULT '{}',
  "settings" jsonb NOT NULL DEFAULT '{}',
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_forms_site_created" to table: "forms"
CREATE INDEX "idx_forms_site_created" ON "forms" ("site_id", "created_at" DESC);
-- create index "idx_forms_site_slug" to table: "forms"
CREATE UNIQUE INDEX "idx_forms_site_slug" ON "forms" ("site_id", "slug");
-- create "import_refs" table
CREATE TABLE "import_refs" (
  "site_id" text NOT NULL,
  "source" text NOT NULL,
  "kind" text NOT NULL,
  "external_id" text NOT NULL,
  "internal_id" uuid NOT NULL,
  "checksum" text NOT NULL DEFAULT '',
  "updated_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("site_id", "source", "kind", "external_id"),
  CONSTRAINT "chk_import_refs_kind" CHECK (kind = ANY (ARRAY['term'::text, 'entry'::text, 'asset'::text]))
);
-- create index "idx_import_refs_internal" to table: "import_refs"
CREATE INDEX "idx_import_refs_internal" ON "import_refs" ("site_id", "internal_id");
-- create "instance_setup_tokens" table
CREATE TABLE "instance_setup_tokens" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "token_hash" character(64) NOT NULL,
  "expires_at" timestamptz NOT NULL,
  "used_at" timestamptz NULL,
  "revoked_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("id")
);
-- create index "idx_instance_setup_tokens_active" to table: "instance_setup_tokens"
CREATE INDEX "idx_instance_setup_tokens_active" ON "instance_setup_tokens" ("expires_at", "used_at", "revoked_at");
-- create index "idx_instance_setup_tokens_hash" to table: "instance_setup_tokens"
CREATE UNIQUE INDEX "idx_instance_setup_tokens_hash" ON "instance_setup_tokens" ("token_hash");
-- create "instance_states" table
CREATE TABLE "instance_states" (
  "id" character varying(32) NOT NULL,
  "maintenance_mode" boolean NOT NULL DEFAULT false,
  "maintenance_reason" character varying(255) NOT NULL DEFAULT '',
  "maintenance_owner" character varying(255) NOT NULL DEFAULT '',
  "maintenance_lease_expires_at" timestamptz NULL,
  "background_paused_at" timestamptz NULL,
  "updated_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("id")
);
-- create "password_reset_tokens" table
CREATE TABLE "password_reset_tokens" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "user_id" uuid NOT NULL,
  "token_hash" text NOT NULL,
  "expires_at" timestamptz NOT NULL,
  "used_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_password_reset_tokens_hash" to table: "password_reset_tokens"
CREATE UNIQUE INDEX "idx_password_reset_tokens_hash" ON "password_reset_tokens" ("token_hash");
-- create index "idx_password_reset_tokens_user" to table: "password_reset_tokens"
CREATE INDEX "idx_password_reset_tokens_user" ON "password_reset_tokens" ("user_id");
-- create "plugin_configs" table
CREATE TABLE "plugin_configs" (
  "plugin_id" text NOT NULL,
  "scope_type" text NOT NULL,
  "scope_id" text NOT NULL DEFAULT '',
  "config_json" jsonb NOT NULL DEFAULT '{}',
  "secret_json_encrypted" text NOT NULL DEFAULT '',
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("plugin_id", "scope_type", "scope_id"),
  CONSTRAINT "chk_plugin_configs_scope_type" CHECK (scope_type = ANY (ARRAY['global'::text, 'site'::text]))
);
-- create "plugin_jobs" table
CREATE TABLE "plugin_jobs" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "plugin_id" text NOT NULL,
  "site_id" text NOT NULL,
  "kind" text NOT NULL,
  "status" text NOT NULL DEFAULT 'pending',
  "payload" jsonb NOT NULL DEFAULT '{}',
  "file_path" text NOT NULL DEFAULT '',
  "file_name" text NOT NULL DEFAULT '',
  "file_size" bigint NOT NULL DEFAULT 0,
  "message" text NOT NULL DEFAULT '',
  "attempts" bigint NOT NULL DEFAULT 0,
  "run_id" uuid NULL,
  "created_by" uuid NULL,
  "started_at" timestamptz NULL,
  "finished_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_plugin_jobs_attempts" CHECK (attempts >= 0),
  CONSTRAINT "chk_plugin_jobs_running_run" CHECK ((status <> 'running'::text) OR (run_id IS NOT NULL)),
  CONSTRAINT "chk_plugin_jobs_status" CHECK (status = ANY (ARRAY['pending'::text, 'running'::text, 'completed'::text, 'failed'::text, 'canceled'::text]))
);
-- create index "idx_plugin_jobs_plugin_status" to table: "plugin_jobs"
CREATE INDEX "idx_plugin_jobs_plugin_status" ON "plugin_jobs" ("plugin_id", "status");
-- create index "idx_plugin_jobs_run" to table: "plugin_jobs"
CREATE INDEX "idx_plugin_jobs_run" ON "plugin_jobs" ("run_id");
-- create index "idx_plugin_jobs_site_id" to table: "plugin_jobs"
CREATE INDEX "idx_plugin_jobs_site_id" ON "plugin_jobs" ("site_id");
-- create "plugin_runners" table
CREATE TABLE "plugin_runners" (
  "id" text NOT NULL,
  "name" text NOT NULL,
  "version" text NOT NULL DEFAULT '',
  "platform" text NOT NULL,
  "mode" text NOT NULL,
  "isolation" jsonb NOT NULL DEFAULT '{}',
  "memory_mb" bigint NOT NULL,
  "max_runs" bigint NOT NULL,
  "egress" boolean NOT NULL DEFAULT false,
  "started_at" timestamptz NOT NULL,
  "last_seen_at" timestamptz NOT NULL,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_plugin_runners_max_runs" CHECK (max_runs > 0),
  CONSTRAINT "chk_plugin_runners_memory" CHECK (memory_mb > 0),
  CONSTRAINT "chk_plugin_runners_mode" CHECK (mode = ANY (ARRAY['container'::text, 'embedded'::text]))
);
-- create index "idx_plugin_runners_last_seen_at" to table: "plugin_runners"
CREATE INDEX "idx_plugin_runners_last_seen_at" ON "plugin_runners" ("last_seen_at");
-- create "plugin_runs" table
CREATE TABLE "plugin_runs" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "plugin_id" text NOT NULL,
  "job_id" uuid NULL,
  "runner_id" text NOT NULL,
  "status" text NOT NULL,
  "plugin_version" text NOT NULL,
  "package_checksum" text NOT NULL,
  "memory_limit_mb" bigint NOT NULL,
  "lease_expires_at" timestamptz NOT NULL,
  "deadline_at" timestamptz NULL,
  "stop_requested_at" timestamptz NULL,
  "stop_reason" text NOT NULL DEFAULT '',
  "started_at" timestamptz NULL,
  "finished_at" timestamptz NULL,
  "exit_code" bigint NULL,
  "error" text NOT NULL DEFAULT '',
  "log_tail" text NOT NULL DEFAULT '',
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_plugin_runs_memory" CHECK (memory_limit_mb > 0),
  CONSTRAINT "chk_plugin_runs_status" CHECK (status = ANY (ARRAY['assigned'::text, 'running'::text, 'stopping'::text, 'succeeded'::text, 'failed'::text, 'stopped'::text, 'lost'::text]))
);
-- create index "idx_plugin_runs_active_plugin" to table: "plugin_runs"
CREATE UNIQUE INDEX "idx_plugin_runs_active_plugin" ON "plugin_runs" ("plugin_id") WHERE ((status = 'assigned'::text) OR (status = 'running'::text) OR (status = 'stopping'::text));
-- create index "idx_plugin_runs_job" to table: "plugin_runs"
CREATE INDEX "idx_plugin_runs_job" ON "plugin_runs" ("job_id");
-- create index "idx_plugin_runs_lease" to table: "plugin_runs"
CREATE INDEX "idx_plugin_runs_lease" ON "plugin_runs" ("lease_expires_at") WHERE ((status = 'assigned'::text) OR (status = 'running'::text) OR (status = 'stopping'::text));
-- create index "idx_plugin_runs_plugin_created" to table: "plugin_runs"
CREATE INDEX "idx_plugin_runs_plugin_created" ON "plugin_runs" ("plugin_id", "created_at" DESC);
-- create index "idx_plugin_runs_runner_status" to table: "plugin_runs"
CREATE INDEX "idx_plugin_runs_runner_status" ON "plugin_runs" ("runner_id", "status");
-- create "plugin_tokens" table
CREATE TABLE "plugin_tokens" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "plugin_id" text NOT NULL,
  "site_id" text NOT NULL,
  "name" text NOT NULL,
  "key_prefix" text NOT NULL,
  "key_hash" text NOT NULL,
  "run_id" uuid NULL,
  "scopes" jsonb NOT NULL DEFAULT '[]',
  "expires_at" timestamptz NULL,
  "revoked_at" timestamptz NULL,
  "last_used_at" timestamptz NULL,
  "created_by" uuid NULL,
  "created_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("id")
);
-- create index "idx_plugin_tokens_hash" to table: "plugin_tokens"
CREATE UNIQUE INDEX "idx_plugin_tokens_hash" ON "plugin_tokens" ("key_hash");
-- create index "idx_plugin_tokens_plugin" to table: "plugin_tokens"
CREATE INDEX "idx_plugin_tokens_plugin" ON "plugin_tokens" ("plugin_id");
-- create index "idx_plugin_tokens_run" to table: "plugin_tokens"
CREATE INDEX "idx_plugin_tokens_run" ON "plugin_tokens" ("run_id");
-- create index "idx_plugin_tokens_site" to table: "plugin_tokens"
CREATE INDEX "idx_plugin_tokens_site" ON "plugin_tokens" ("site_id");
-- create "plugins" table
CREATE TABLE "plugins" (
  "id" text NOT NULL,
  "name" text NOT NULL,
  "description" text NOT NULL DEFAULT '',
  "kind" text NOT NULL,
  "source" text NOT NULL,
  "version" text NOT NULL,
  "site_id" text NULL,
  "managed" boolean NOT NULL DEFAULT false,
  "lifecycle" text NOT NULL DEFAULT '',
  "package_path" text NOT NULL DEFAULT '',
  "package_checksum" text NOT NULL DEFAULT '',
  "package_size" bigint NOT NULL DEFAULT 0,
  "manifest" jsonb NOT NULL DEFAULT '{}',
  "requested_permissions" jsonb NOT NULL DEFAULT '[]',
  "granted_permissions" jsonb NOT NULL DEFAULT '[]',
  "approval_state" text NOT NULL DEFAULT 'not_required',
  "approved_at" timestamptz NULL,
  "approved_by" uuid NULL,
  "enabled" boolean NOT NULL DEFAULT false,
  "runtime_state" text NOT NULL DEFAULT 'disabled',
  "health_status" text NOT NULL DEFAULT 'inactive',
  "last_error" text NULL,
  "capabilities" jsonb NOT NULL DEFAULT '[]',
  "restart_count" bigint NOT NULL DEFAULT 0,
  "consecutive_failures" bigint NOT NULL DEFAULT 0,
  "next_retry_at" timestamptz NULL,
  "retry_version" text NOT NULL DEFAULT '',
  "last_started_at" timestamptz NULL,
  "last_heartbeat_at" timestamptz NULL,
  "status_payload" jsonb NOT NULL DEFAULT '{}',
  "enabled_at" timestamptz NULL,
  "disabled_at" timestamptz NULL,
  "installed_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_plugins_approval_state" CHECK (approval_state = ANY (ARRAY['not_required'::text, 'pending'::text, 'approved'::text])),
  CONSTRAINT "chk_plugins_health_status" CHECK (health_status = ANY (ARRAY['inactive'::text, 'healthy'::text, 'failed'::text])),
  CONSTRAINT "chk_plugins_kind" CHECK (kind = ANY (ARRAY['builtin'::text, 'sidecar'::text])),
  CONSTRAINT "chk_plugins_lifecycle" CHECK (lifecycle = ANY (ARRAY[''::text, 'job'::text, 'service'::text])),
  CONSTRAINT "chk_plugins_package_size" CHECK (package_size >= 0),
  CONSTRAINT "chk_plugins_runtime_state" CHECK (runtime_state = ANY (ARRAY['disabled'::text, 'starting'::text, 'running'::text, 'failed'::text, 'stopped'::text]))
);
-- create index "idx_plugins_site" to table: "plugins"
CREATE INDEX "idx_plugins_site" ON "plugins" ("site_id");
-- create "restore_recovery_states" table
CREATE TABLE "restore_recovery_states" (
  "id" character varying(32) NOT NULL,
  "recovery_required" boolean NOT NULL DEFAULT false,
  "reason" character varying(255) NOT NULL DEFAULT '',
  "owner" character varying(255) NOT NULL DEFAULT '',
  "updated_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("id")
);
-- create "restore_runs" table
CREATE TABLE "restore_runs" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "backup_run_id" uuid NOT NULL,
  "status" text NOT NULL,
  "triggered_by" uuid NULL,
  "pre_restore_backup_id" uuid NULL,
  "phase" character varying(16) NOT NULL DEFAULT '',
  "progress_percent" bigint NOT NULL DEFAULT 0,
  "error_message" text NULL,
  "locked_by" text NOT NULL DEFAULT '',
  "locked_until" timestamptz NULL,
  "started_at" timestamptz NULL,
  "completed_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_restore_runs_status" CHECK (status = ANY (ARRAY['pending'::text, 'running'::text, 'succeeded'::text, 'failed'::text]))
);
-- create index "idx_restore_runs_claim" to table: "restore_runs"
CREATE INDEX "idx_restore_runs_claim" ON "restore_runs" ("status", "locked_by", "locked_until");
-- create index "idx_restore_runs_created_at" to table: "restore_runs"
CREATE INDEX "idx_restore_runs_created_at" ON "restore_runs" ("created_at" DESC);
-- create "role_permissions" table
CREATE TABLE "role_permissions" (
  "role_id" uuid NOT NULL,
  "permission" text NOT NULL,
  PRIMARY KEY ("role_id", "permission")
);
-- create "roles" table
CREATE TABLE "roles" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "key" text NOT NULL,
  "name" text NOT NULL,
  "description" text NOT NULL DEFAULT '',
  "is_system" boolean NOT NULL DEFAULT false,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_roles_key" to table: "roles"
CREATE UNIQUE INDEX "idx_roles_key" ON "roles" ("key");
-- create "settings" table
CREATE TABLE "settings" (
  "key" text NOT NULL,
  "value" jsonb NOT NULL,
  "description" text NOT NULL DEFAULT '',
  "updated_at" timestamptz NOT NULL,
  "updated_by" uuid NULL,
  PRIMARY KEY ("key")
);
-- create "site_api_keys" table
CREATE TABLE "site_api_keys" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "site_id" text NOT NULL,
  "name" text NOT NULL,
  "key_prefix" text NOT NULL,
  "key_hash" text NOT NULL,
  "expires_at" timestamptz NULL,
  "revoked_at" timestamptz NULL,
  "last_used_at" timestamptz NULL,
  "created_by" uuid NULL,
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_site_api_keys_active" to table: "site_api_keys"
CREATE INDEX "idx_site_api_keys_active" ON "site_api_keys" ("site_id", "revoked_at", "expires_at");
-- create index "idx_site_api_keys_hash" to table: "site_api_keys"
CREATE UNIQUE INDEX "idx_site_api_keys_hash" ON "site_api_keys" ("key_hash");
-- create "site_locales" table
CREATE TABLE "site_locales" (
  "site_id" text NOT NULL,
  "code" text NOT NULL,
  "name" text NOT NULL,
  "fallback_code" text NULL,
  "is_default" boolean NOT NULL DEFAULT false,
  "position" bigint NOT NULL DEFAULT 0,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("site_id", "code"),
  CONSTRAINT "fk_site_locales_fallback" FOREIGN KEY ("site_id", "fallback_code") REFERENCES "site_locales" ("site_id", "code") ON UPDATE CASCADE ON DELETE NO ACTION,
  CONSTRAINT "chk_site_locales_code" CHECK (code ~ '^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?$'::text),
  CONSTRAINT "chk_site_locales_fallback_not_self" CHECK ((fallback_code IS NULL) OR (fallback_code <> code))
);
-- create index "idx_site_locales_default" to table: "site_locales"
CREATE UNIQUE INDEX "idx_site_locales_default" ON "site_locales" ("site_id") WHERE is_default;
-- create "sites" table
CREATE TABLE "sites" (
  "id" text NOT NULL,
  "name" text NOT NULL,
  "domain" text NOT NULL DEFAULT '',
  "description" text NOT NULL DEFAULT '',
  "logo_url" text NOT NULL DEFAULT '',
  "api_mode_override" text NULL,
  "api_access_mode" text NOT NULL DEFAULT 'public',
  "storage_provider" text NOT NULL DEFAULT 'r2',
  "r2_bucket" text NOT NULL DEFAULT '',
  "r2_access_key" text NOT NULL DEFAULT '',
  "r2_secret_key" text NOT NULL DEFAULT '',
  "r2_endpoint" text NOT NULL DEFAULT '',
  "r2_public_url" text NOT NULL DEFAULT '',
  "s3_bucket" text NOT NULL DEFAULT '',
  "s3_access_key" text NOT NULL DEFAULT '',
  "s3_secret_key" text NOT NULL DEFAULT '',
  "s3_region" text NOT NULL DEFAULT 'us-east-1',
  "s3_endpoint" text NOT NULL DEFAULT '',
  "s3_is_private" boolean NOT NULL DEFAULT false,
  "cloudfront_url" text NOT NULL DEFAULT '',
  "cloudfront_key_id" text NOT NULL DEFAULT '',
  "agent_access_enabled" boolean NOT NULL DEFAULT true,
  "agent_publish_enabled" boolean NOT NULL DEFAULT false,
  "preview_url" text NOT NULL DEFAULT '',
  "is_active" boolean NOT NULL,
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_sites_api_access_mode" CHECK (api_access_mode = ANY (ARRAY['public'::text, 'api_key_required'::text])),
  CONSTRAINT "chk_sites_api_mode_override" CHECK ((api_mode_override IS NULL) OR (api_mode_override = ANY (ARRAY['rest'::text, 'graphql'::text, 'both'::text, 'disabled'::text]))),
  CONSTRAINT "chk_sites_storage_provider" CHECK (storage_provider = ANY (ARRAY['r2'::text, 's3'::text, 'local'::text]))
);
-- create "taxonomy_definitions" table
CREATE TABLE "taxonomy_definitions" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "site_id" text NOT NULL,
  "key" text NOT NULL,
  "name" text NOT NULL,
  "description" text NOT NULL DEFAULT '',
  "mode" text NOT NULL,
  "is_system" boolean NOT NULL DEFAULT false,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_taxonomy_definitions_mode" CHECK (mode = ANY (ARRAY['hierarchical'::text, 'flat'::text]))
);
-- create index "idx_taxonomy_definitions_site_key" to table: "taxonomy_definitions"
CREATE UNIQUE INDEX "idx_taxonomy_definitions_site_key" ON "taxonomy_definitions" ("site_id", "key");
-- create "taxonomy_term_translations" table
CREATE TABLE "taxonomy_term_translations" (
  "taxonomy_term_id" uuid NOT NULL,
  "locale_code" text NOT NULL,
  "site_id" text NOT NULL,
  "taxonomy_definition_id" uuid NOT NULL,
  "name" text NOT NULL,
  "slug" text NOT NULL,
  "description" text NOT NULL DEFAULT '',
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("taxonomy_term_id", "locale_code")
);
-- create index "idx_taxonomy_term_translations_site_id" to table: "taxonomy_term_translations"
CREATE INDEX "idx_taxonomy_term_translations_site_id" ON "taxonomy_term_translations" ("site_id");
-- create index "idx_taxonomy_term_translations_slug" to table: "taxonomy_term_translations"
CREATE UNIQUE INDEX "idx_taxonomy_term_translations_slug" ON "taxonomy_term_translations" ("taxonomy_definition_id", "locale_code", "slug");
-- create "taxonomy_terms" table
CREATE TABLE "taxonomy_terms" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "taxonomy_definition_id" uuid NOT NULL,
  "site_id" text NOT NULL,
  "parent_id" uuid NULL,
  "name" text NOT NULL,
  "slug" text NOT NULL,
  "description" text NOT NULL DEFAULT '',
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "fk_taxonomy_terms_parent" FOREIGN KEY ("parent_id") REFERENCES "taxonomy_terms" ("id") ON UPDATE NO ACTION ON DELETE SET NULL
);
-- create index "idx_taxonomy_terms_parent" to table: "taxonomy_terms"
CREATE INDEX "idx_taxonomy_terms_parent" ON "taxonomy_terms" ("parent_id");
-- create index "idx_taxonomy_terms_site_id" to table: "taxonomy_terms"
CREATE INDEX "idx_taxonomy_terms_site_id" ON "taxonomy_terms" ("site_id");
-- create index "idx_taxonomy_terms_taxonomy_slug" to table: "taxonomy_terms"
CREATE UNIQUE INDEX "idx_taxonomy_terms_taxonomy_slug" ON "taxonomy_terms" ("taxonomy_definition_id", "slug");
-- create "user_login_challenges" table
CREATE TABLE "user_login_challenges" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "user_id" uuid NOT NULL,
  "token_hash" character(64) NOT NULL,
  "credentials_fingerprint" character(64) NOT NULL,
  "public_key_jwk" text NOT NULL,
  "public_key_thumbprint" character varying(43) NOT NULL,
  "device_name" text NOT NULL DEFAULT '',
  "ip_address" text NOT NULL DEFAULT '',
  "response_mode" character varying(16) NOT NULL,
  "attempts" bigint NOT NULL DEFAULT 0,
  "expires_at" timestamptz NOT NULL,
  "consumed_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_user_login_challenge_attempts" CHECK (attempts >= 0),
  CONSTRAINT "chk_user_login_challenge_response_mode" CHECK ((response_mode)::text = ANY ((ARRAY['cookie'::character varying, 'token'::character varying])::text[]))
);
-- create index "idx_user_login_challenges_consumed" to table: "user_login_challenges"
CREATE INDEX "idx_user_login_challenges_consumed" ON "user_login_challenges" ("consumed_at");
-- create index "idx_user_login_challenges_expiry" to table: "user_login_challenges"
CREATE INDEX "idx_user_login_challenges_expiry" ON "user_login_challenges" ("expires_at");
-- create index "idx_user_login_challenges_hash" to table: "user_login_challenges"
CREATE UNIQUE INDEX "idx_user_login_challenges_hash" ON "user_login_challenges" ("token_hash");
-- create index "idx_user_login_challenges_user" to table: "user_login_challenges"
CREATE INDEX "idx_user_login_challenges_user" ON "user_login_challenges" ("user_id");
-- create "user_recovery_codes" table
CREATE TABLE "user_recovery_codes" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "user_id" uuid NOT NULL,
  "code_hash" character(64) NOT NULL,
  "used_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_user_recovery_codes_hash" to table: "user_recovery_codes"
CREATE UNIQUE INDEX "idx_user_recovery_codes_hash" ON "user_recovery_codes" ("code_hash");
-- create index "idx_user_recovery_codes_used" to table: "user_recovery_codes"
CREATE INDEX "idx_user_recovery_codes_used" ON "user_recovery_codes" ("used_at");
-- create index "idx_user_recovery_codes_user" to table: "user_recovery_codes"
CREATE INDEX "idx_user_recovery_codes_user" ON "user_recovery_codes" ("user_id");
-- create "user_sessions" table
CREATE TABLE "user_sessions" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "user_id" uuid NOT NULL,
  "public_key_jwk" text NOT NULL,
  "public_key_thumbprint" character varying(43) NOT NULL,
  "device_name" text NOT NULL DEFAULT '',
  "ip_address" text NOT NULL DEFAULT '',
  "last_seen_at" timestamptz NOT NULL,
  "reauthenticated_at" timestamptz NOT NULL,
  "expires_at" timestamptz NOT NULL,
  "revoked_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  "pending_password_hash" text NULL,
  "pending_password_expires_at" timestamptz NULL,
  "pending_password_fingerprint" character(64) NULL,
  "pending_password_mfa_enrolled_at" timestamptz NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_session_pending_password" CHECK (((pending_password_hash IS NULL) AND (pending_password_expires_at IS NULL) AND (pending_password_fingerprint IS NULL) AND (pending_password_mfa_enrolled_at IS NULL)) OR ((pending_password_hash IS NOT NULL) AND (pending_password_expires_at IS NOT NULL) AND (pending_password_fingerprint IS NOT NULL) AND (pending_password_mfa_enrolled_at IS NOT NULL)))
);
-- create index "idx_sessions_pending_password_expiry" to table: "user_sessions"
CREATE INDEX "idx_sessions_pending_password_expiry" ON "user_sessions" ("pending_password_expires_at");
-- create index "idx_user_sessions_expiry" to table: "user_sessions"
CREATE INDEX "idx_user_sessions_expiry" ON "user_sessions" ("expires_at");
-- create index "idx_user_sessions_key_thumbprint" to table: "user_sessions"
CREATE INDEX "idx_user_sessions_key_thumbprint" ON "user_sessions" ("public_key_thumbprint");
-- create index "idx_user_sessions_revoked" to table: "user_sessions"
CREATE INDEX "idx_user_sessions_revoked" ON "user_sessions" ("revoked_at");
-- create index "idx_user_sessions_user" to table: "user_sessions"
CREATE INDEX "idx_user_sessions_user" ON "user_sessions" ("user_id");
-- create "user_sites" table
CREATE TABLE "user_sites" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "user_id" uuid NOT NULL,
  "site_id" text NOT NULL,
  "role" text NOT NULL DEFAULT 'author',
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_user_sites_site" to table: "user_sites"
CREATE INDEX "idx_user_sites_site" ON "user_sites" ("site_id");
-- create index "idx_user_sites_user_site" to table: "user_sites"
CREATE UNIQUE INDEX "idx_user_sites_user_site" ON "user_sites" ("user_id", "site_id");
-- create "user_totp_credentials" table
CREATE TABLE "user_totp_credentials" (
  "user_id" uuid NOT NULL,
  "secret_ciphertext" text NOT NULL DEFAULT '',
  "enabled_at" timestamptz NULL,
  "last_used_step" bigint NULL,
  "failed_attempts" bigint NOT NULL DEFAULT 0,
  "locked_until" timestamptz NULL,
  "pending_secret_ciphertext" text NOT NULL DEFAULT '',
  "pending_token_hash" character(64) NULL,
  "pending_expires_at" timestamptz NULL,
  "pending_attempts" bigint NOT NULL DEFAULT 0,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("user_id"),
  CONSTRAINT "chk_user_totp_failed_attempts" CHECK (failed_attempts >= 0),
  CONSTRAINT "chk_user_totp_pending_attempts" CHECK (pending_attempts >= 0)
);
-- create index "idx_user_totp_pending_token_hash" to table: "user_totp_credentials"
CREATE UNIQUE INDEX "idx_user_totp_pending_token_hash" ON "user_totp_credentials" ("pending_token_hash");
-- create "users" table
CREATE TABLE "users" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "email" text NOT NULL,
  "name" text NOT NULL DEFAULT '',
  "password_hash" text NULL,
  "avatar_url" text NOT NULL DEFAULT '',
  "bio" text NOT NULL DEFAULT '',
  "role" text NOT NULL DEFAULT 'author',
  "is_verified" boolean NOT NULL DEFAULT false,
  "is_approved" boolean NOT NULL,
  "is_active" boolean NOT NULL,
  "must_change_password" boolean NOT NULL DEFAULT false,
  "last_login_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  "ui_locale" text NOT NULL DEFAULT 'en',
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_users_email_normalized" CHECK (email = lower(btrim(email))),
  CONSTRAINT "chk_users_password_hash_argon2id" CHECK (password_hash ~~ '$argon2id$v=19$%'::text),
  CONSTRAINT "chk_users_ui_locale" CHECK (ui_locale ~ '^[a-z]{2,3}(-[A-Z][a-z]{3})?(-([A-Z]{2}|[0-9]{3}))?$'::text)
);
-- create index "idx_users_email" to table: "users"
CREATE UNIQUE INDEX "idx_users_email" ON "users" ("email");
-- create "webhook_attempts" table
CREATE TABLE "webhook_attempts" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "webhook_delivery_id" uuid NOT NULL,
  "attempt_number" bigint NOT NULL,
  "target_url" text NOT NULL,
  "started_at" timestamptz NOT NULL,
  "finished_at" timestamptz NOT NULL,
  "http_status" bigint NULL,
  "duration_ms" bigint NOT NULL DEFAULT 0,
  "error_code" character varying(64) NOT NULL DEFAULT '',
  "error_message" character varying(2000) NOT NULL DEFAULT '',
  "request_headers" jsonb NOT NULL DEFAULT '{}',
  "request_body_preview" text NOT NULL DEFAULT '',
  "request_body_sha256" character(64) NOT NULL,
  "request_body_truncated" boolean NOT NULL DEFAULT false,
  "response_headers" jsonb NOT NULL DEFAULT '{}',
  "response_body_preview" text NOT NULL DEFAULT '',
  "response_body_truncated" boolean NOT NULL DEFAULT false,
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_webhook_attempt_number" CHECK (attempt_number > 0)
);
-- create index "idx_webhook_attempt_number" to table: "webhook_attempts"
CREATE UNIQUE INDEX "idx_webhook_attempt_number" ON "webhook_attempts" ("webhook_delivery_id", "attempt_number");
-- create "webhook_deliveries" table
CREATE TABLE "webhook_deliveries" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "webhook_outbox_event_id" uuid NOT NULL,
  "webhook_endpoint_id" uuid NOT NULL,
  "generation" bigint NOT NULL DEFAULT 0,
  "replay_of_id" uuid NULL,
  "status" character varying(16) NOT NULL DEFAULT 'pending',
  "attempt_count" bigint NOT NULL DEFAULT 0,
  "next_attempt_at" timestamptz NOT NULL,
  "locked_by" character varying(128) NOT NULL DEFAULT '',
  "locked_until" timestamptz NULL,
  "last_http_status" bigint NULL,
  "last_duration_ms" bigint NULL,
  "last_error_code" character varying(64) NOT NULL DEFAULT '',
  "last_error_message" character varying(2000) NOT NULL DEFAULT '',
  "succeeded_at" timestamptz NULL,
  "failed_at" timestamptz NULL,
  "retention_until" timestamptz NOT NULL,
  "prepared_payload" jsonb NOT NULL DEFAULT '{}',
  "target_url" text NOT NULL,
  "headers_snapshot_ciphertext" text NOT NULL,
  "signing_secret_ciphertext" text NOT NULL,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "fk_webhook_deliveries_replay_of" FOREIGN KEY ("replay_of_id") REFERENCES "webhook_deliveries" ("id") ON UPDATE CASCADE ON DELETE SET NULL,
  CONSTRAINT "chk_webhook_delivery_attempts" CHECK (attempt_count >= 0),
  CONSTRAINT "chk_webhook_delivery_generation" CHECK (generation >= 0),
  CONSTRAINT "chk_webhook_delivery_status" CHECK ((status)::text = ANY ((ARRAY['pending'::character varying, 'processing'::character varying, 'succeeded'::character varying, 'failed'::character varying, 'canceled'::character varying])::text[]))
);
-- create index "idx_webhook_deliveries_endpoint" to table: "webhook_deliveries"
CREATE INDEX "idx_webhook_deliveries_endpoint" ON "webhook_deliveries" ("webhook_endpoint_id", "created_at" DESC);
-- create index "idx_webhook_deliveries_replay" to table: "webhook_deliveries"
CREATE INDEX "idx_webhook_deliveries_replay" ON "webhook_deliveries" ("replay_of_id") WHERE (replay_of_id IS NOT NULL);
-- create index "idx_webhook_deliveries_retention_until" to table: "webhook_deliveries"
CREATE INDEX "idx_webhook_deliveries_retention_until" ON "webhook_deliveries" ("retention_until");
-- create index "idx_webhook_delivery_claim" to table: "webhook_deliveries"
CREATE INDEX "idx_webhook_delivery_claim" ON "webhook_deliveries" ("status", "next_attempt_at", "locked_until");
-- create index "idx_webhook_delivery_generation" to table: "webhook_deliveries"
CREATE UNIQUE INDEX "idx_webhook_delivery_generation" ON "webhook_deliveries" ("webhook_outbox_event_id", "webhook_endpoint_id", "generation");
-- create "webhook_endpoints" table
CREATE TABLE "webhook_endpoints" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "site_id" text NOT NULL,
  "name" character varying(120) NOT NULL,
  "description" character varying(500) NOT NULL DEFAULT '',
  "url" character varying(2048) NOT NULL,
  "status" character varying(16) NOT NULL DEFAULT 'active',
  "api_version" character varying(16) NOT NULL DEFAULT '2026-07-01',
  "payload_mode" character varying(16) NOT NULL DEFAULT 'full',
  "filters" jsonb NOT NULL DEFAULT '{}',
  "payload_mappings" jsonb NOT NULL DEFAULT '{}',
  "signing_secret_ciphertext" text NOT NULL,
  "previous_signing_secret_ciphertext" text NOT NULL DEFAULT '',
  "previous_secret_expires_at" timestamptz NULL,
  "log_retention_days" bigint NOT NULL DEFAULT 30,
  "created_by" uuid NULL,
  "updated_by" uuid NULL,
  "last_success_at" timestamptz NULL,
  "last_failure_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_webhook_api_version" CHECK ((api_version)::text = '2026-07-01'::text),
  CONSTRAINT "chk_webhook_endpoint_status" CHECK ((status)::text = ANY ((ARRAY['active'::character varying, 'paused'::character varying])::text[])),
  CONSTRAINT "chk_webhook_payload_mode" CHECK ((payload_mode)::text = ANY ((ARRAY['full'::character varying, 'minimal'::character varying, 'custom'::character varying])::text[])),
  CONSTRAINT "chk_webhook_retention" CHECK (log_retention_days = ANY (ARRAY[(7)::bigint, (30)::bigint, (90)::bigint]))
);
-- create index "idx_webhook_endpoints_site_name" to table: "webhook_endpoints"
CREATE UNIQUE INDEX "idx_webhook_endpoints_site_name" ON "webhook_endpoints" ("site_id", "name");
-- create index "idx_webhook_endpoints_site_status" to table: "webhook_endpoints"
CREATE INDEX "idx_webhook_endpoints_site_status" ON "webhook_endpoints" ("site_id", "status");
-- create "webhook_event_subscriptions" table
CREATE TABLE "webhook_event_subscriptions" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "webhook_endpoint_id" uuid NOT NULL,
  "event_type" character varying(80) NOT NULL,
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_webhook_event_subscriptions_event_type" to table: "webhook_event_subscriptions"
CREATE INDEX "idx_webhook_event_subscriptions_event_type" ON "webhook_event_subscriptions" ("event_type");
-- create index "idx_webhook_subscription_event" to table: "webhook_event_subscriptions"
CREATE UNIQUE INDEX "idx_webhook_subscription_event" ON "webhook_event_subscriptions" ("webhook_endpoint_id", "event_type");
-- create "webhook_headers" table
CREATE TABLE "webhook_headers" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "webhook_endpoint_id" uuid NOT NULL,
  "name" character varying(128) NOT NULL,
  "value_ciphertext" text NOT NULL,
  "is_secret" boolean NOT NULL DEFAULT false,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_webhook_header_name" to table: "webhook_headers"
CREATE UNIQUE INDEX "idx_webhook_header_name" ON "webhook_headers" ("webhook_endpoint_id", "name");
-- create "webhook_outbox_events" table
CREATE TABLE "webhook_outbox_events" (
  "id" uuid NOT NULL,
  "site_id" text NOT NULL,
  "event_type" character varying(80) NOT NULL,
  "api_version" character varying(16) NOT NULL DEFAULT '2026-07-01',
  "aggregate_type" character varying(40) NOT NULL,
  "aggregate_id" character varying(128) NOT NULL,
  "actor_type" character varying(16) NOT NULL,
  "actor_id" uuid NULL,
  "source" character varying(32) NOT NULL,
  "correlation_id" character varying(128) NOT NULL DEFAULT '',
  "data" jsonb NOT NULL DEFAULT '{}',
  "is_test" boolean NOT NULL DEFAULT false,
  "occurred_at" timestamptz NOT NULL,
  "locked_by" character varying(128) NOT NULL DEFAULT '',
  "locked_until" timestamptz NULL,
  "dispatched_at" timestamptz NULL,
  "created_at" timestamptz NOT NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_webhook_actor_type" CHECK ((actor_type)::text = ANY ((ARRAY['user'::character varying, 'system'::character varying])::text[])),
  CONSTRAINT "chk_webhook_outbox_api_version" CHECK ((api_version)::text = '2026-07-01'::text),
  CONSTRAINT "chk_webhook_source" CHECK ((source)::text = ANY ((ARRAY['admin_api'::character varying, 'mcp'::character varying, 'scheduler'::character varying, 'asset_worker'::character varying, 'system'::character varying])::text[]))
);
-- create index "idx_webhook_outbox_dispatch" to table: "webhook_outbox_events"
CREATE INDEX "idx_webhook_outbox_dispatch" ON "webhook_outbox_events" ("dispatched_at", "locked_until", "occurred_at");
-- create index "idx_webhook_outbox_events_occurred_at" to table: "webhook_outbox_events"
CREATE INDEX "idx_webhook_outbox_events_occurred_at" ON "webhook_outbox_events" ("occurred_at");
-- create index "idx_webhook_outbox_events_site_id" to table: "webhook_outbox_events"
CREATE INDEX "idx_webhook_outbox_events_site_id" ON "webhook_outbox_events" ("site_id");
-- create "workflow_definitions" table
CREATE TABLE "workflow_definitions" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "site_id" text NOT NULL,
  "key" text NOT NULL,
  "name" text NOT NULL,
  "description" text NOT NULL DEFAULT '',
  "is_system" boolean NOT NULL DEFAULT false,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_workflow_definitions_site_key" to table: "workflow_definitions"
CREATE UNIQUE INDEX "idx_workflow_definitions_site_key" ON "workflow_definitions" ("site_id", "key");
-- create "workflow_stages" table
CREATE TABLE "workflow_stages" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "workflow_definition_id" uuid NOT NULL,
  "key" text NOT NULL,
  "name" text NOT NULL,
  "position" bigint NOT NULL,
  "color" text NOT NULL DEFAULT '',
  "is_initial" boolean NOT NULL DEFAULT false,
  "is_final" boolean NOT NULL DEFAULT false,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_workflow_stages_definition_key" to table: "workflow_stages"
CREATE UNIQUE INDEX "idx_workflow_stages_definition_key" ON "workflow_stages" ("workflow_definition_id", "key");
-- create index "idx_workflow_stages_definition_position" to table: "workflow_stages"
CREATE UNIQUE INDEX "idx_workflow_stages_definition_position" ON "workflow_stages" ("workflow_definition_id", "position");
-- create "workflow_transitions" table
CREATE TABLE "workflow_transitions" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "workflow_definition_id" uuid NOT NULL,
  "key" text NOT NULL,
  "name" text NOT NULL,
  "from_stage_key" text NOT NULL,
  "to_stage_key" text NOT NULL,
  "allowed_roles" jsonb NOT NULL DEFAULT '[]',
  "requires_schedule" boolean NOT NULL DEFAULT false,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("id")
);
-- create index "idx_workflow_transitions_definition_key" to table: "workflow_transitions"
CREATE UNIQUE INDEX "idx_workflow_transitions_definition_key" ON "workflow_transitions" ("workflow_definition_id", "key");
-- modify "agent_authorizations" table
ALTER TABLE "agent_authorizations" ADD CONSTRAINT "fk_agent_authorizations_grant" FOREIGN KEY ("grant_id") REFERENCES "agent_grants" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, ADD CONSTRAINT "fk_agent_authorizations_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "agent_grant_sites" table
ALTER TABLE "agent_grant_sites" ADD CONSTRAINT "fk_agent_grant_sites_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE, ADD CONSTRAINT "fk_agent_grants_sites" FOREIGN KEY ("grant_id") REFERENCES "agent_grants" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "agent_grants" table
ALTER TABLE "agent_grants" ADD CONSTRAINT "fk_agent_grants_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "agent_idempotency_keys" table
ALTER TABLE "agent_idempotency_keys" ADD CONSTRAINT "fk_agent_idempotency_keys_grant" FOREIGN KEY ("grant_id") REFERENCES "agent_grants" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "agent_tokens" table
ALTER TABLE "agent_tokens" ADD CONSTRAINT "fk_agent_tokens_grant" FOREIGN KEY ("grant_id") REFERENCES "agent_grants" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "api_cache_policies" table
ALTER TABLE "api_cache_policies" ADD CONSTRAINT "fk_api_cache_policies_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE, ADD CONSTRAINT "fk_api_cache_policies_updater" FOREIGN KEY ("updated_by") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE SET NULL;
-- modify "api_usage_hourly" table
ALTER TABLE "api_usage_hourly" ADD CONSTRAINT "fk_api_usage_hourly_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "asset_folders" table
ALTER TABLE "asset_folders" ADD CONSTRAINT "fk_asset_folders_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "asset_translations" table
ALTER TABLE "asset_translations" ADD CONSTRAINT "fk_asset_translations_asset" FOREIGN KEY ("asset_id") REFERENCES "assets" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, ADD CONSTRAINT "fk_asset_translations_locale" FOREIGN KEY ("site_id", "locale_code") REFERENCES "site_locales" ("site_id", "code") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "asset_variants" table
ALTER TABLE "asset_variants" ADD CONSTRAINT "fk_asset_variants_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE, ADD CONSTRAINT "fk_assets_variants" FOREIGN KEY ("asset_id") REFERENCES "assets" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "assets" table
ALTER TABLE "assets" ADD CONSTRAINT "fk_assets_folder" FOREIGN KEY ("folder_id") REFERENCES "asset_folders" ("id") ON UPDATE NO ACTION ON DELETE NO ACTION, ADD CONSTRAINT "fk_assets_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE, ADD CONSTRAINT "fk_assets_uploader" FOREIGN KEY ("uploader_id") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE SET NULL;
-- modify "audit_logs" table
ALTER TABLE "audit_logs" ADD CONSTRAINT "fk_audit_logs_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE NO ACTION ON DELETE SET NULL, ADD CONSTRAINT "fk_audit_logs_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE SET NULL;
-- modify "backup_runs" table
ALTER TABLE "backup_runs" ADD CONSTRAINT "fk_backup_runs_repository" FOREIGN KEY ("repository_id") REFERENCES "backup_repositories" ("id") ON UPDATE CASCADE ON DELETE RESTRICT;
-- modify "content_entries" table
ALTER TABLE "content_entries" ADD CONSTRAINT "fk_content_entries_author" FOREIGN KEY ("author_id") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE SET NULL, ADD CONSTRAINT "fk_content_entries_content_type" FOREIGN KEY ("content_type_id") REFERENCES "content_types" ("id") ON UPDATE NO ACTION ON DELETE NO ACTION, ADD CONSTRAINT "fk_content_entries_creator" FOREIGN KEY ("created_by") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE SET NULL, ADD CONSTRAINT "fk_content_entries_draft_version" FOREIGN KEY ("draft_version_id") REFERENCES "content_versions" ("id") ON UPDATE NO ACTION ON DELETE SET NULL, ADD CONSTRAINT "fk_content_entries_locale" FOREIGN KEY ("site_id", "locale_code") REFERENCES "site_locales" ("site_id", "code") ON UPDATE CASCADE ON DELETE NO ACTION, ADD CONSTRAINT "fk_content_entries_published_version" FOREIGN KEY ("published_version_id") REFERENCES "content_versions" ("id") ON UPDATE NO ACTION ON DELETE SET NULL, ADD CONSTRAINT "fk_content_entries_reviewer" FOREIGN KEY ("reviewed_by") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE SET NULL, ADD CONSTRAINT "fk_content_entries_scheduled_version" FOREIGN KEY ("scheduled_version_id") REFERENCES "content_versions" ("id") ON UPDATE NO ACTION ON DELETE SET NULL, ADD CONSTRAINT "fk_content_entries_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE, ADD CONSTRAINT "fk_content_entries_translation_group" FOREIGN KEY ("translation_group_id", "content_type_id") REFERENCES "content_translation_groups" ("id", "content_type_id") ON UPDATE NO ACTION ON DELETE CASCADE, ADD CONSTRAINT "fk_content_entries_updater" FOREIGN KEY ("updated_by") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE SET NULL;
-- modify "content_preview_tokens" table
ALTER TABLE "content_preview_tokens" ADD CONSTRAINT "fk_content_preview_tokens_entry" FOREIGN KEY ("content_entry_id") REFERENCES "content_entries" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, ADD CONSTRAINT "fk_content_preview_tokens_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE, ADD CONSTRAINT "fk_content_preview_tokens_user" FOREIGN KEY ("created_by") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "content_slug_history" table
ALTER TABLE "content_slug_history" ADD CONSTRAINT "fk_content_slug_history_content_entry" FOREIGN KEY ("content_entry_id") REFERENCES "content_entries" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, ADD CONSTRAINT "fk_content_slug_history_content_type" FOREIGN KEY ("content_type_id") REFERENCES "content_types" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "content_translation_groups" table
ALTER TABLE "content_translation_groups" ADD CONSTRAINT "fk_content_translation_groups_content_type" FOREIGN KEY ("content_type_id", "is_single") REFERENCES "content_types" ("id", "is_single") ON UPDATE CASCADE ON DELETE CASCADE, ADD CONSTRAINT "fk_content_translation_groups_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "content_type_taxonomies" table
ALTER TABLE "content_type_taxonomies" ADD CONSTRAINT "fk_content_type_taxonomies_taxonomy_definition" FOREIGN KEY ("taxonomy_definition_id") REFERENCES "taxonomy_definitions" ("id") ON UPDATE NO ACTION ON DELETE NO ACTION, ADD CONSTRAINT "fk_content_types_taxonomies" FOREIGN KEY ("content_type_id") REFERENCES "content_types" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "content_types" table
ALTER TABLE "content_types" ADD CONSTRAINT "fk_content_types_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE, ADD CONSTRAINT "fk_content_types_workflow" FOREIGN KEY ("workflow_definition_id") REFERENCES "workflow_definitions" ("id") ON UPDATE NO ACTION ON DELETE NO ACTION;
-- modify "content_version_assets" table
ALTER TABLE "content_version_assets" ADD CONSTRAINT "fk_content_version_assets_asset" FOREIGN KEY ("asset_id") REFERENCES "assets" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, ADD CONSTRAINT "fk_content_version_assets_content_version" FOREIGN KEY ("content_version_id") REFERENCES "content_versions" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "content_version_references" table
ALTER TABLE "content_version_references" ADD CONSTRAINT "fk_content_version_references_content_entry" FOREIGN KEY ("content_entry_id") REFERENCES "content_entries" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, ADD CONSTRAINT "fk_content_version_references_content_version" FOREIGN KEY ("content_version_id") REFERENCES "content_versions" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "content_version_terms" table
ALTER TABLE "content_version_terms" ADD CONSTRAINT "fk_content_version_terms_taxonomy_definition" FOREIGN KEY ("taxonomy_definition_id") REFERENCES "taxonomy_definitions" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, ADD CONSTRAINT "fk_content_version_terms_taxonomy_term" FOREIGN KEY ("taxonomy_term_id") REFERENCES "taxonomy_terms" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, ADD CONSTRAINT "fk_content_versions_terms" FOREIGN KEY ("content_version_id") REFERENCES "content_versions" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "content_versions" table
ALTER TABLE "content_versions" ADD CONSTRAINT "fk_content_entries_versions" FOREIGN KEY ("content_entry_id") REFERENCES "content_entries" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, ADD CONSTRAINT "fk_content_versions_author" FOREIGN KEY ("author_id") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE SET NULL, ADD CONSTRAINT "fk_content_versions_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE, ADD CONSTRAINT "fk_content_versions_user" FOREIGN KEY ("created_by") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE SET NULL;
-- modify "email_outbox_messages" table
ALTER TABLE "email_outbox_messages" ADD CONSTRAINT "fk_email_outbox_messages_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "email_verification_tokens" table
ALTER TABLE "email_verification_tokens" ADD CONSTRAINT "fk_email_verification_tokens_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "form_responses" table
ALTER TABLE "form_responses" ADD CONSTRAINT "fk_form_responses_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE, ADD CONSTRAINT "fk_forms_responses" FOREIGN KEY ("form_id") REFERENCES "forms" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "form_translations" table
ALTER TABLE "form_translations" ADD CONSTRAINT "fk_form_translations_form" FOREIGN KEY ("form_id") REFERENCES "forms" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, ADD CONSTRAINT "fk_form_translations_locale" FOREIGN KEY ("site_id", "locale_code") REFERENCES "site_locales" ("site_id", "code") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "forms" table
ALTER TABLE "forms" ADD CONSTRAINT "fk_forms_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "import_refs" table
ALTER TABLE "import_refs" ADD CONSTRAINT "fk_import_refs_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "password_reset_tokens" table
ALTER TABLE "password_reset_tokens" ADD CONSTRAINT "fk_password_reset_tokens_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "plugin_configs" table
ALTER TABLE "plugin_configs" ADD CONSTRAINT "fk_plugins_configs" FOREIGN KEY ("plugin_id") REFERENCES "plugins" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "plugin_jobs" table
ALTER TABLE "plugin_jobs" ADD CONSTRAINT "fk_plugin_jobs_claim_run" FOREIGN KEY ("run_id") REFERENCES "plugin_runs" ("id") ON UPDATE NO ACTION ON DELETE SET NULL, ADD CONSTRAINT "fk_plugin_jobs_creator" FOREIGN KEY ("created_by") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE SET NULL, ADD CONSTRAINT "fk_plugin_jobs_plugin" FOREIGN KEY ("plugin_id") REFERENCES "plugins" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, ADD CONSTRAINT "fk_plugin_jobs_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "plugin_runs" table
ALTER TABLE "plugin_runs" ADD CONSTRAINT "fk_plugin_runs_job" FOREIGN KEY ("job_id") REFERENCES "plugin_jobs" ("id") ON UPDATE NO ACTION ON DELETE SET NULL, ADD CONSTRAINT "fk_plugin_runs_plugin" FOREIGN KEY ("plugin_id") REFERENCES "plugins" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "plugin_tokens" table
ALTER TABLE "plugin_tokens" ADD CONSTRAINT "fk_plugin_tokens_creator" FOREIGN KEY ("created_by") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE SET NULL, ADD CONSTRAINT "fk_plugin_tokens_plugin" FOREIGN KEY ("plugin_id") REFERENCES "plugins" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, ADD CONSTRAINT "fk_plugin_tokens_run" FOREIGN KEY ("run_id") REFERENCES "plugin_runs" ("id") ON UPDATE NO ACTION ON DELETE CASCADE, ADD CONSTRAINT "fk_plugin_tokens_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "plugins" table
ALTER TABLE "plugins" ADD CONSTRAINT "fk_plugins_approver" FOREIGN KEY ("approved_by") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE SET NULL, ADD CONSTRAINT "fk_plugins_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "role_permissions" table
ALTER TABLE "role_permissions" ADD CONSTRAINT "fk_roles_permissions" FOREIGN KEY ("role_id") REFERENCES "roles" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "settings" table
ALTER TABLE "settings" ADD CONSTRAINT "fk_settings_updater" FOREIGN KEY ("updated_by") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE SET NULL;
-- modify "site_api_keys" table
ALTER TABLE "site_api_keys" ADD CONSTRAINT "fk_site_api_keys_creator" FOREIGN KEY ("created_by") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE SET NULL, ADD CONSTRAINT "fk_site_api_keys_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "site_locales" table
ALTER TABLE "site_locales" ADD CONSTRAINT "fk_site_locales_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "taxonomy_definitions" table
ALTER TABLE "taxonomy_definitions" ADD CONSTRAINT "fk_taxonomy_definitions_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "taxonomy_term_translations" table
ALTER TABLE "taxonomy_term_translations" ADD CONSTRAINT "fk_taxonomy_term_translations_locale" FOREIGN KEY ("site_id", "locale_code") REFERENCES "site_locales" ("site_id", "code") ON UPDATE CASCADE ON DELETE CASCADE, ADD CONSTRAINT "fk_taxonomy_term_translations_term" FOREIGN KEY ("taxonomy_term_id") REFERENCES "taxonomy_terms" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "taxonomy_terms" table
ALTER TABLE "taxonomy_terms" ADD CONSTRAINT "fk_taxonomy_definitions_terms" FOREIGN KEY ("taxonomy_definition_id") REFERENCES "taxonomy_definitions" ("id") ON UPDATE CASCADE ON DELETE CASCADE, ADD CONSTRAINT "fk_taxonomy_terms_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "user_login_challenges" table
ALTER TABLE "user_login_challenges" ADD CONSTRAINT "fk_user_login_challenges_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "user_recovery_codes" table
ALTER TABLE "user_recovery_codes" ADD CONSTRAINT "fk_user_recovery_codes_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "user_sessions" table
ALTER TABLE "user_sessions" ADD CONSTRAINT "fk_user_sessions_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "user_sites" table
ALTER TABLE "user_sites" ADD CONSTRAINT "fk_sites_users" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE, ADD CONSTRAINT "fk_users_sites" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "user_totp_credentials" table
ALTER TABLE "user_totp_credentials" ADD CONSTRAINT "fk_user_totp_credentials_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE CASCADE;
-- modify "webhook_attempts" table
ALTER TABLE "webhook_attempts" ADD CONSTRAINT "fk_webhook_attempts_delivery" FOREIGN KEY ("webhook_delivery_id") REFERENCES "webhook_deliveries" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "webhook_deliveries" table
ALTER TABLE "webhook_deliveries" ADD CONSTRAINT "fk_webhook_deliveries_endpoint" FOREIGN KEY ("webhook_endpoint_id") REFERENCES "webhook_endpoints" ("id") ON UPDATE CASCADE ON DELETE CASCADE, ADD CONSTRAINT "fk_webhook_deliveries_event" FOREIGN KEY ("webhook_outbox_event_id") REFERENCES "webhook_outbox_events" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "webhook_endpoints" table
ALTER TABLE "webhook_endpoints" ADD CONSTRAINT "fk_webhook_endpoints_creator" FOREIGN KEY ("created_by") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE SET NULL, ADD CONSTRAINT "fk_webhook_endpoints_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE, ADD CONSTRAINT "fk_webhook_endpoints_updater" FOREIGN KEY ("updated_by") REFERENCES "users" ("id") ON UPDATE NO ACTION ON DELETE SET NULL;
-- modify "webhook_event_subscriptions" table
ALTER TABLE "webhook_event_subscriptions" ADD CONSTRAINT "fk_webhook_endpoints_subscriptions" FOREIGN KEY ("webhook_endpoint_id") REFERENCES "webhook_endpoints" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "webhook_headers" table
ALTER TABLE "webhook_headers" ADD CONSTRAINT "fk_webhook_endpoints_headers" FOREIGN KEY ("webhook_endpoint_id") REFERENCES "webhook_endpoints" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "webhook_outbox_events" table
ALTER TABLE "webhook_outbox_events" ADD CONSTRAINT "fk_webhook_outbox_events_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "workflow_definitions" table
ALTER TABLE "workflow_definitions" ADD CONSTRAINT "fk_workflow_definitions_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "workflow_stages" table
ALTER TABLE "workflow_stages" ADD CONSTRAINT "fk_workflow_definitions_stages" FOREIGN KEY ("workflow_definition_id") REFERENCES "workflow_definitions" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- modify "workflow_transitions" table
ALTER TABLE "workflow_transitions" ADD CONSTRAINT "fk_workflow_definitions_transitions" FOREIGN KEY ("workflow_definition_id") REFERENCES "workflow_definitions" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
