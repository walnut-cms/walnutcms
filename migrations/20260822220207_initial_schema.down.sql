-- reverse: modify "workflow_transitions" table
ALTER TABLE "workflow_transitions" DROP CONSTRAINT "fk_workflow_definitions_transitions";
-- reverse: modify "workflow_stages" table
ALTER TABLE "workflow_stages" DROP CONSTRAINT "fk_workflow_definitions_stages";
-- reverse: modify "workflow_definitions" table
ALTER TABLE "workflow_definitions" DROP CONSTRAINT "fk_workflow_definitions_site";
-- reverse: modify "webhook_outbox_events" table
ALTER TABLE "webhook_outbox_events" DROP CONSTRAINT "fk_webhook_outbox_events_site";
-- reverse: modify "webhook_headers" table
ALTER TABLE "webhook_headers" DROP CONSTRAINT "fk_webhook_endpoints_headers";
-- reverse: modify "webhook_event_subscriptions" table
ALTER TABLE "webhook_event_subscriptions" DROP CONSTRAINT "fk_webhook_endpoints_subscriptions";
-- reverse: modify "webhook_endpoints" table
ALTER TABLE "webhook_endpoints" DROP CONSTRAINT "fk_webhook_endpoints_updater", DROP CONSTRAINT "fk_webhook_endpoints_site", DROP CONSTRAINT "fk_webhook_endpoints_creator";
-- reverse: modify "webhook_deliveries" table
ALTER TABLE "webhook_deliveries" DROP CONSTRAINT "fk_webhook_deliveries_event", DROP CONSTRAINT "fk_webhook_deliveries_endpoint";
-- reverse: modify "webhook_attempts" table
ALTER TABLE "webhook_attempts" DROP CONSTRAINT "fk_webhook_attempts_delivery";
-- reverse: modify "user_totp_credentials" table
ALTER TABLE "user_totp_credentials" DROP CONSTRAINT "fk_user_totp_credentials_user";
-- reverse: modify "user_sites" table
ALTER TABLE "user_sites" DROP CONSTRAINT "fk_users_sites", DROP CONSTRAINT "fk_sites_users";
-- reverse: modify "user_sessions" table
ALTER TABLE "user_sessions" DROP CONSTRAINT "fk_user_sessions_user";
-- reverse: modify "user_recovery_codes" table
ALTER TABLE "user_recovery_codes" DROP CONSTRAINT "fk_user_recovery_codes_user";
-- reverse: modify "user_login_challenges" table
ALTER TABLE "user_login_challenges" DROP CONSTRAINT "fk_user_login_challenges_user";
-- reverse: modify "taxonomy_terms" table
ALTER TABLE "taxonomy_terms" DROP CONSTRAINT "fk_taxonomy_terms_site", DROP CONSTRAINT "fk_taxonomy_definitions_terms";
-- reverse: modify "taxonomy_term_translations" table
ALTER TABLE "taxonomy_term_translations" DROP CONSTRAINT "fk_taxonomy_term_translations_term", DROP CONSTRAINT "fk_taxonomy_term_translations_locale";
-- reverse: modify "taxonomy_definitions" table
ALTER TABLE "taxonomy_definitions" DROP CONSTRAINT "fk_taxonomy_definitions_site";
-- reverse: modify "site_locales" table
ALTER TABLE "site_locales" DROP CONSTRAINT "fk_site_locales_site";
-- reverse: modify "site_api_keys" table
ALTER TABLE "site_api_keys" DROP CONSTRAINT "fk_site_api_keys_site", DROP CONSTRAINT "fk_site_api_keys_creator";
-- reverse: modify "settings" table
ALTER TABLE "settings" DROP CONSTRAINT "fk_settings_updater";
-- reverse: modify "role_permissions" table
ALTER TABLE "role_permissions" DROP CONSTRAINT "fk_roles_permissions";
-- reverse: modify "plugins" table
ALTER TABLE "plugins" DROP CONSTRAINT "fk_plugins_site", DROP CONSTRAINT "fk_plugins_approver";
-- reverse: modify "plugin_tokens" table
ALTER TABLE "plugin_tokens" DROP CONSTRAINT "fk_plugin_tokens_site", DROP CONSTRAINT "fk_plugin_tokens_run", DROP CONSTRAINT "fk_plugin_tokens_plugin", DROP CONSTRAINT "fk_plugin_tokens_creator";
-- reverse: modify "plugin_runs" table
ALTER TABLE "plugin_runs" DROP CONSTRAINT "fk_plugin_runs_plugin", DROP CONSTRAINT "fk_plugin_runs_job";
-- reverse: modify "plugin_jobs" table
ALTER TABLE "plugin_jobs" DROP CONSTRAINT "fk_plugin_jobs_site", DROP CONSTRAINT "fk_plugin_jobs_plugin", DROP CONSTRAINT "fk_plugin_jobs_creator", DROP CONSTRAINT "fk_plugin_jobs_claim_run";
-- reverse: modify "plugin_configs" table
ALTER TABLE "plugin_configs" DROP CONSTRAINT "fk_plugins_configs";
-- reverse: modify "password_reset_tokens" table
ALTER TABLE "password_reset_tokens" DROP CONSTRAINT "fk_password_reset_tokens_user";
-- reverse: modify "import_refs" table
ALTER TABLE "import_refs" DROP CONSTRAINT "fk_import_refs_site";
-- reverse: modify "forms" table
ALTER TABLE "forms" DROP CONSTRAINT "fk_forms_site";
-- reverse: modify "form_translations" table
ALTER TABLE "form_translations" DROP CONSTRAINT "fk_form_translations_locale", DROP CONSTRAINT "fk_form_translations_form";
-- reverse: modify "form_responses" table
ALTER TABLE "form_responses" DROP CONSTRAINT "fk_forms_responses", DROP CONSTRAINT "fk_form_responses_site";
-- reverse: modify "email_verification_tokens" table
ALTER TABLE "email_verification_tokens" DROP CONSTRAINT "fk_email_verification_tokens_user";
-- reverse: modify "email_outbox_messages" table
ALTER TABLE "email_outbox_messages" DROP CONSTRAINT "fk_email_outbox_messages_user";
-- reverse: modify "content_versions" table
ALTER TABLE "content_versions" DROP CONSTRAINT "fk_content_versions_user", DROP CONSTRAINT "fk_content_versions_site", DROP CONSTRAINT "fk_content_versions_author", DROP CONSTRAINT "fk_content_entries_versions";
-- reverse: modify "content_version_terms" table
ALTER TABLE "content_version_terms" DROP CONSTRAINT "fk_content_versions_terms", DROP CONSTRAINT "fk_content_version_terms_taxonomy_term", DROP CONSTRAINT "fk_content_version_terms_taxonomy_definition";
-- reverse: modify "content_version_references" table
ALTER TABLE "content_version_references" DROP CONSTRAINT "fk_content_version_references_content_version", DROP CONSTRAINT "fk_content_version_references_content_entry";
-- reverse: modify "content_version_assets" table
ALTER TABLE "content_version_assets" DROP CONSTRAINT "fk_content_version_assets_content_version", DROP CONSTRAINT "fk_content_version_assets_asset";
-- reverse: modify "content_types" table
ALTER TABLE "content_types" DROP CONSTRAINT "fk_content_types_workflow", DROP CONSTRAINT "fk_content_types_site";
-- reverse: modify "content_type_taxonomies" table
ALTER TABLE "content_type_taxonomies" DROP CONSTRAINT "fk_content_types_taxonomies", DROP CONSTRAINT "fk_content_type_taxonomies_taxonomy_definition";
-- reverse: modify "content_translation_groups" table
ALTER TABLE "content_translation_groups" DROP CONSTRAINT "fk_content_translation_groups_site", DROP CONSTRAINT "fk_content_translation_groups_content_type";
-- reverse: modify "content_slug_history" table
ALTER TABLE "content_slug_history" DROP CONSTRAINT "fk_content_slug_history_content_type", DROP CONSTRAINT "fk_content_slug_history_content_entry";
-- reverse: modify "content_preview_tokens" table
ALTER TABLE "content_preview_tokens" DROP CONSTRAINT "fk_content_preview_tokens_user", DROP CONSTRAINT "fk_content_preview_tokens_site", DROP CONSTRAINT "fk_content_preview_tokens_entry";
-- reverse: modify "content_entries" table
ALTER TABLE "content_entries" DROP CONSTRAINT "fk_content_entries_updater", DROP CONSTRAINT "fk_content_entries_translation_group", DROP CONSTRAINT "fk_content_entries_site", DROP CONSTRAINT "fk_content_entries_scheduled_version", DROP CONSTRAINT "fk_content_entries_reviewer", DROP CONSTRAINT "fk_content_entries_published_version", DROP CONSTRAINT "fk_content_entries_locale", DROP CONSTRAINT "fk_content_entries_draft_version", DROP CONSTRAINT "fk_content_entries_creator", DROP CONSTRAINT "fk_content_entries_content_type", DROP CONSTRAINT "fk_content_entries_author";
-- reverse: modify "backup_runs" table
ALTER TABLE "backup_runs" DROP CONSTRAINT "fk_backup_runs_repository";
-- reverse: modify "audit_logs" table
ALTER TABLE "audit_logs" DROP CONSTRAINT "fk_audit_logs_user", DROP CONSTRAINT "fk_audit_logs_site";
-- reverse: modify "assets" table
ALTER TABLE "assets" DROP CONSTRAINT "fk_assets_uploader", DROP CONSTRAINT "fk_assets_site", DROP CONSTRAINT "fk_assets_folder";
-- reverse: modify "asset_variants" table
ALTER TABLE "asset_variants" DROP CONSTRAINT "fk_assets_variants", DROP CONSTRAINT "fk_asset_variants_site";
-- reverse: modify "asset_translations" table
ALTER TABLE "asset_translations" DROP CONSTRAINT "fk_asset_translations_locale", DROP CONSTRAINT "fk_asset_translations_asset";
-- reverse: modify "asset_folders" table
ALTER TABLE "asset_folders" DROP CONSTRAINT "fk_asset_folders_site";
-- reverse: modify "api_usage_hourly" table
ALTER TABLE "api_usage_hourly" DROP CONSTRAINT "fk_api_usage_hourly_site";
-- reverse: modify "api_cache_policies" table
ALTER TABLE "api_cache_policies" DROP CONSTRAINT "fk_api_cache_policies_updater", DROP CONSTRAINT "fk_api_cache_policies_site";
-- reverse: modify "agent_tokens" table
ALTER TABLE "agent_tokens" DROP CONSTRAINT "fk_agent_tokens_grant";
-- reverse: modify "agent_idempotency_keys" table
ALTER TABLE "agent_idempotency_keys" DROP CONSTRAINT "fk_agent_idempotency_keys_grant";
-- reverse: modify "agent_grants" table
ALTER TABLE "agent_grants" DROP CONSTRAINT "fk_agent_grants_user";
-- reverse: modify "agent_grant_sites" table
ALTER TABLE "agent_grant_sites" DROP CONSTRAINT "fk_agent_grants_sites", DROP CONSTRAINT "fk_agent_grant_sites_site";
-- reverse: modify "agent_authorizations" table
ALTER TABLE "agent_authorizations" DROP CONSTRAINT "fk_agent_authorizations_user", DROP CONSTRAINT "fk_agent_authorizations_grant";
-- reverse: create index "idx_workflow_transitions_definition_key" to table: "workflow_transitions"
DROP INDEX "idx_workflow_transitions_definition_key";
-- reverse: create "workflow_transitions" table
DROP TABLE "workflow_transitions";
-- reverse: create index "idx_workflow_stages_definition_position" to table: "workflow_stages"
DROP INDEX "idx_workflow_stages_definition_position";
-- reverse: create index "idx_workflow_stages_definition_key" to table: "workflow_stages"
DROP INDEX "idx_workflow_stages_definition_key";
-- reverse: create "workflow_stages" table
DROP TABLE "workflow_stages";
-- reverse: create index "idx_workflow_definitions_site_key" to table: "workflow_definitions"
DROP INDEX "idx_workflow_definitions_site_key";
-- reverse: create "workflow_definitions" table
DROP TABLE "workflow_definitions";
-- reverse: create index "idx_webhook_outbox_events_site_id" to table: "webhook_outbox_events"
DROP INDEX "idx_webhook_outbox_events_site_id";
-- reverse: create index "idx_webhook_outbox_events_occurred_at" to table: "webhook_outbox_events"
DROP INDEX "idx_webhook_outbox_events_occurred_at";
-- reverse: create index "idx_webhook_outbox_dispatch" to table: "webhook_outbox_events"
DROP INDEX "idx_webhook_outbox_dispatch";
-- reverse: create "webhook_outbox_events" table
DROP TABLE "webhook_outbox_events";
-- reverse: create index "idx_webhook_header_name" to table: "webhook_headers"
DROP INDEX "idx_webhook_header_name";
-- reverse: create "webhook_headers" table
DROP TABLE "webhook_headers";
-- reverse: create index "idx_webhook_subscription_event" to table: "webhook_event_subscriptions"
DROP INDEX "idx_webhook_subscription_event";
-- reverse: create index "idx_webhook_event_subscriptions_event_type" to table: "webhook_event_subscriptions"
DROP INDEX "idx_webhook_event_subscriptions_event_type";
-- reverse: create "webhook_event_subscriptions" table
DROP TABLE "webhook_event_subscriptions";
-- reverse: create index "idx_webhook_endpoints_site_status" to table: "webhook_endpoints"
DROP INDEX "idx_webhook_endpoints_site_status";
-- reverse: create index "idx_webhook_endpoints_site_name" to table: "webhook_endpoints"
DROP INDEX "idx_webhook_endpoints_site_name";
-- reverse: create "webhook_endpoints" table
DROP TABLE "webhook_endpoints";
-- reverse: create index "idx_webhook_delivery_generation" to table: "webhook_deliveries"
DROP INDEX "idx_webhook_delivery_generation";
-- reverse: create index "idx_webhook_delivery_claim" to table: "webhook_deliveries"
DROP INDEX "idx_webhook_delivery_claim";
-- reverse: create index "idx_webhook_deliveries_retention_until" to table: "webhook_deliveries"
DROP INDEX "idx_webhook_deliveries_retention_until";
-- reverse: create index "idx_webhook_deliveries_replay" to table: "webhook_deliveries"
DROP INDEX "idx_webhook_deliveries_replay";
-- reverse: create index "idx_webhook_deliveries_endpoint" to table: "webhook_deliveries"
DROP INDEX "idx_webhook_deliveries_endpoint";
-- reverse: create "webhook_deliveries" table
DROP TABLE "webhook_deliveries";
-- reverse: create index "idx_webhook_attempt_number" to table: "webhook_attempts"
DROP INDEX "idx_webhook_attempt_number";
-- reverse: create "webhook_attempts" table
DROP TABLE "webhook_attempts";
-- reverse: create index "idx_users_email" to table: "users"
DROP INDEX "idx_users_email";
-- reverse: create "users" table
DROP TABLE "users";
-- reverse: create index "idx_user_totp_pending_token_hash" to table: "user_totp_credentials"
DROP INDEX "idx_user_totp_pending_token_hash";
-- reverse: create "user_totp_credentials" table
DROP TABLE "user_totp_credentials";
-- reverse: create index "idx_user_sites_user_site" to table: "user_sites"
DROP INDEX "idx_user_sites_user_site";
-- reverse: create index "idx_user_sites_site" to table: "user_sites"
DROP INDEX "idx_user_sites_site";
-- reverse: create "user_sites" table
DROP TABLE "user_sites";
-- reverse: create index "idx_user_sessions_user" to table: "user_sessions"
DROP INDEX "idx_user_sessions_user";
-- reverse: create index "idx_user_sessions_revoked" to table: "user_sessions"
DROP INDEX "idx_user_sessions_revoked";
-- reverse: create index "idx_user_sessions_key_thumbprint" to table: "user_sessions"
DROP INDEX "idx_user_sessions_key_thumbprint";
-- reverse: create index "idx_user_sessions_expiry" to table: "user_sessions"
DROP INDEX "idx_user_sessions_expiry";
-- reverse: create index "idx_sessions_pending_password_expiry" to table: "user_sessions"
DROP INDEX "idx_sessions_pending_password_expiry";
-- reverse: create "user_sessions" table
DROP TABLE "user_sessions";
-- reverse: create index "idx_user_recovery_codes_user" to table: "user_recovery_codes"
DROP INDEX "idx_user_recovery_codes_user";
-- reverse: create index "idx_user_recovery_codes_used" to table: "user_recovery_codes"
DROP INDEX "idx_user_recovery_codes_used";
-- reverse: create index "idx_user_recovery_codes_hash" to table: "user_recovery_codes"
DROP INDEX "idx_user_recovery_codes_hash";
-- reverse: create "user_recovery_codes" table
DROP TABLE "user_recovery_codes";
-- reverse: create index "idx_user_login_challenges_user" to table: "user_login_challenges"
DROP INDEX "idx_user_login_challenges_user";
-- reverse: create index "idx_user_login_challenges_hash" to table: "user_login_challenges"
DROP INDEX "idx_user_login_challenges_hash";
-- reverse: create index "idx_user_login_challenges_expiry" to table: "user_login_challenges"
DROP INDEX "idx_user_login_challenges_expiry";
-- reverse: create index "idx_user_login_challenges_consumed" to table: "user_login_challenges"
DROP INDEX "idx_user_login_challenges_consumed";
-- reverse: create "user_login_challenges" table
DROP TABLE "user_login_challenges";
-- reverse: create index "idx_taxonomy_terms_taxonomy_slug" to table: "taxonomy_terms"
DROP INDEX "idx_taxonomy_terms_taxonomy_slug";
-- reverse: create index "idx_taxonomy_terms_site_id" to table: "taxonomy_terms"
DROP INDEX "idx_taxonomy_terms_site_id";
-- reverse: create index "idx_taxonomy_terms_parent" to table: "taxonomy_terms"
DROP INDEX "idx_taxonomy_terms_parent";
-- reverse: create "taxonomy_terms" table
DROP TABLE "taxonomy_terms";
-- reverse: create index "idx_taxonomy_term_translations_slug" to table: "taxonomy_term_translations"
DROP INDEX "idx_taxonomy_term_translations_slug";
-- reverse: create index "idx_taxonomy_term_translations_site_id" to table: "taxonomy_term_translations"
DROP INDEX "idx_taxonomy_term_translations_site_id";
-- reverse: create "taxonomy_term_translations" table
DROP TABLE "taxonomy_term_translations";
-- reverse: create index "idx_taxonomy_definitions_site_key" to table: "taxonomy_definitions"
DROP INDEX "idx_taxonomy_definitions_site_key";
-- reverse: create "taxonomy_definitions" table
DROP TABLE "taxonomy_definitions";
-- reverse: create "sites" table
DROP TABLE "sites";
-- reverse: create index "idx_site_locales_default" to table: "site_locales"
DROP INDEX "idx_site_locales_default";
-- reverse: create "site_locales" table
DROP TABLE "site_locales";
-- reverse: create index "idx_site_api_keys_hash" to table: "site_api_keys"
DROP INDEX "idx_site_api_keys_hash";
-- reverse: create index "idx_site_api_keys_active" to table: "site_api_keys"
DROP INDEX "idx_site_api_keys_active";
-- reverse: create "site_api_keys" table
DROP TABLE "site_api_keys";
-- reverse: create "settings" table
DROP TABLE "settings";
-- reverse: create index "idx_roles_key" to table: "roles"
DROP INDEX "idx_roles_key";
-- reverse: create "roles" table
DROP TABLE "roles";
-- reverse: create "role_permissions" table
DROP TABLE "role_permissions";
-- reverse: create index "idx_restore_runs_created_at" to table: "restore_runs"
DROP INDEX "idx_restore_runs_created_at";
-- reverse: create index "idx_restore_runs_claim" to table: "restore_runs"
DROP INDEX "idx_restore_runs_claim";
-- reverse: create "restore_runs" table
DROP TABLE "restore_runs";
-- reverse: create "restore_recovery_states" table
DROP TABLE "restore_recovery_states";
-- reverse: create index "idx_plugins_site" to table: "plugins"
DROP INDEX "idx_plugins_site";
-- reverse: create "plugins" table
DROP TABLE "plugins";
-- reverse: create index "idx_plugin_tokens_site" to table: "plugin_tokens"
DROP INDEX "idx_plugin_tokens_site";
-- reverse: create index "idx_plugin_tokens_run" to table: "plugin_tokens"
DROP INDEX "idx_plugin_tokens_run";
-- reverse: create index "idx_plugin_tokens_plugin" to table: "plugin_tokens"
DROP INDEX "idx_plugin_tokens_plugin";
-- reverse: create index "idx_plugin_tokens_hash" to table: "plugin_tokens"
DROP INDEX "idx_plugin_tokens_hash";
-- reverse: create "plugin_tokens" table
DROP TABLE "plugin_tokens";
-- reverse: create index "idx_plugin_runs_runner_status" to table: "plugin_runs"
DROP INDEX "idx_plugin_runs_runner_status";
-- reverse: create index "idx_plugin_runs_plugin_created" to table: "plugin_runs"
DROP INDEX "idx_plugin_runs_plugin_created";
-- reverse: create index "idx_plugin_runs_lease" to table: "plugin_runs"
DROP INDEX "idx_plugin_runs_lease";
-- reverse: create index "idx_plugin_runs_job" to table: "plugin_runs"
DROP INDEX "idx_plugin_runs_job";
-- reverse: create index "idx_plugin_runs_active_plugin" to table: "plugin_runs"
DROP INDEX "idx_plugin_runs_active_plugin";
-- reverse: create "plugin_runs" table
DROP TABLE "plugin_runs";
-- reverse: create index "idx_plugin_runners_last_seen_at" to table: "plugin_runners"
DROP INDEX "idx_plugin_runners_last_seen_at";
-- reverse: create "plugin_runners" table
DROP TABLE "plugin_runners";
-- reverse: create index "idx_plugin_jobs_site_id" to table: "plugin_jobs"
DROP INDEX "idx_plugin_jobs_site_id";
-- reverse: create index "idx_plugin_jobs_run" to table: "plugin_jobs"
DROP INDEX "idx_plugin_jobs_run";
-- reverse: create index "idx_plugin_jobs_plugin_status" to table: "plugin_jobs"
DROP INDEX "idx_plugin_jobs_plugin_status";
-- reverse: create "plugin_jobs" table
DROP TABLE "plugin_jobs";
-- reverse: create "plugin_configs" table
DROP TABLE "plugin_configs";
-- reverse: create index "idx_password_reset_tokens_user" to table: "password_reset_tokens"
DROP INDEX "idx_password_reset_tokens_user";
-- reverse: create index "idx_password_reset_tokens_hash" to table: "password_reset_tokens"
DROP INDEX "idx_password_reset_tokens_hash";
-- reverse: create "password_reset_tokens" table
DROP TABLE "password_reset_tokens";
-- reverse: create "instance_states" table
DROP TABLE "instance_states";
-- reverse: create index "idx_instance_setup_tokens_hash" to table: "instance_setup_tokens"
DROP INDEX "idx_instance_setup_tokens_hash";
-- reverse: create index "idx_instance_setup_tokens_active" to table: "instance_setup_tokens"
DROP INDEX "idx_instance_setup_tokens_active";
-- reverse: create "instance_setup_tokens" table
DROP TABLE "instance_setup_tokens";
-- reverse: create index "idx_import_refs_internal" to table: "import_refs"
DROP INDEX "idx_import_refs_internal";
-- reverse: create "import_refs" table
DROP TABLE "import_refs";
-- reverse: create index "idx_forms_site_slug" to table: "forms"
DROP INDEX "idx_forms_site_slug";
-- reverse: create index "idx_forms_site_created" to table: "forms"
DROP INDEX "idx_forms_site_created";
-- reverse: create "forms" table
DROP TABLE "forms";
-- reverse: create index "idx_form_translations_site_id" to table: "form_translations"
DROP INDEX "idx_form_translations_site_id";
-- reverse: create "form_translations" table
DROP TABLE "form_translations";
-- reverse: create index "idx_form_responses_spam_submitted" to table: "form_responses"
DROP INDEX "idx_form_responses_spam_submitted";
-- reverse: create index "idx_form_responses_site_submitted" to table: "form_responses"
DROP INDEX "idx_form_responses_site_submitted";
-- reverse: create index "idx_form_responses_form_unread" to table: "form_responses"
DROP INDEX "idx_form_responses_form_unread";
-- reverse: create index "idx_form_responses_form_submitted" to table: "form_responses"
DROP INDEX "idx_form_responses_form_submitted";
-- reverse: create "form_responses" table
DROP TABLE "form_responses";
-- reverse: create index "idx_email_verification_tokens_user" to table: "email_verification_tokens"
DROP INDEX "idx_email_verification_tokens_user";
-- reverse: create index "idx_email_verification_tokens_token_hash" to table: "email_verification_tokens"
DROP INDEX "idx_email_verification_tokens_token_hash";
-- reverse: create "email_verification_tokens" table
DROP TABLE "email_verification_tokens";
-- reverse: create index "idx_email_outbox_user_kind" to table: "email_outbox_messages"
DROP INDEX "idx_email_outbox_user_kind";
-- reverse: create index "idx_email_outbox_finished" to table: "email_outbox_messages"
DROP INDEX "idx_email_outbox_finished";
-- reverse: create index "idx_email_outbox_due" to table: "email_outbox_messages"
DROP INDEX "idx_email_outbox_due";
-- reverse: create "email_outbox_messages" table
DROP TABLE "email_outbox_messages";
-- reverse: create index "idx_device_proof_replays_expiry" to table: "device_proof_replays"
DROP INDEX "idx_device_proof_replays_expiry";
-- reverse: create "device_proof_replays" table
DROP TABLE "device_proof_replays";
-- reverse: create index "idx_content_versions_site_id" to table: "content_versions"
DROP INDEX "idx_content_versions_site_id";
-- reverse: create index "idx_content_versions_entry_version" to table: "content_versions"
DROP INDEX "idx_content_versions_entry_version";
-- reverse: create "content_versions" table
DROP TABLE "content_versions";
-- reverse: create index "idx_content_version_terms_term" to table: "content_version_terms"
DROP INDEX "idx_content_version_terms_term";
-- reverse: create index "idx_content_version_terms_taxonomy" to table: "content_version_terms"
DROP INDEX "idx_content_version_terms_taxonomy";
-- reverse: create "content_version_terms" table
DROP TABLE "content_version_terms";
-- reverse: create index "idx_content_version_references_entry" to table: "content_version_references"
DROP INDEX "idx_content_version_references_entry";
-- reverse: create "content_version_references" table
DROP TABLE "content_version_references";
-- reverse: create index "idx_content_version_assets_asset" to table: "content_version_assets"
DROP INDEX "idx_content_version_assets_asset";
-- reverse: create "content_version_assets" table
DROP TABLE "content_version_assets";
-- reverse: create index "idx_content_types_site_key" to table: "content_types"
DROP INDEX "idx_content_types_site_key";
-- reverse: create index "idx_content_types_id_single" to table: "content_types"
DROP INDEX "idx_content_types_id_single";
-- reverse: create "content_types" table
DROP TABLE "content_types";
-- reverse: create index "idx_content_type_taxonomies_type_taxonomy" to table: "content_type_taxonomies"
DROP INDEX "idx_content_type_taxonomies_type_taxonomy";
-- reverse: create index "idx_content_type_taxonomies_type" to table: "content_type_taxonomies"
DROP INDEX "idx_content_type_taxonomies_type";
-- reverse: create "content_type_taxonomies" table
DROP TABLE "content_type_taxonomies";
-- reverse: create index "idx_content_translation_groups_site_id" to table: "content_translation_groups"
DROP INDEX "idx_content_translation_groups_site_id";
-- reverse: create index "idx_content_translation_groups_single" to table: "content_translation_groups"
DROP INDEX "idx_content_translation_groups_single";
-- reverse: create index "idx_content_translation_groups_id_type" to table: "content_translation_groups"
DROP INDEX "idx_content_translation_groups_id_type";
-- reverse: create index "idx_content_translation_groups_content_type_id" to table: "content_translation_groups"
DROP INDEX "idx_content_translation_groups_content_type_id";
-- reverse: create "content_translation_groups" table
DROP TABLE "content_translation_groups";
-- reverse: create index "idx_content_slug_history_entry" to table: "content_slug_history"
DROP INDEX "idx_content_slug_history_entry";
-- reverse: create "content_slug_history" table
DROP TABLE "content_slug_history";
-- reverse: create index "idx_content_preview_tokens_token_hash" to table: "content_preview_tokens"
DROP INDEX "idx_content_preview_tokens_token_hash";
-- reverse: create index "idx_content_preview_tokens_site_id" to table: "content_preview_tokens"
DROP INDEX "idx_content_preview_tokens_site_id";
-- reverse: create index "idx_content_preview_tokens_expires_at" to table: "content_preview_tokens"
DROP INDEX "idx_content_preview_tokens_expires_at";
-- reverse: create index "idx_content_preview_tokens_created_by" to table: "content_preview_tokens"
DROP INDEX "idx_content_preview_tokens_created_by";
-- reverse: create index "idx_content_preview_tokens_content_entry_id" to table: "content_preview_tokens"
DROP INDEX "idx_content_preview_tokens_content_entry_id";
-- reverse: create "content_preview_tokens" table
DROP TABLE "content_preview_tokens";
-- reverse: create index "idx_content_entries_type_stage" to table: "content_entries"
DROP INDEX "idx_content_entries_type_stage";
-- reverse: create index "idx_content_entries_title_trgm" to table: "content_entries"
DROP INDEX "idx_content_entries_title_trgm";
-- reverse: create index "idx_content_entries_stage" to table: "content_entries"
DROP INDEX "idx_content_entries_stage";
-- reverse: create index "idx_content_entries_slug_trgm" to table: "content_entries"
DROP INDEX "idx_content_entries_slug_trgm";
-- reverse: create index "idx_content_entries_site_type_slug" to table: "content_entries"
DROP INDEX "idx_content_entries_site_type_slug";
-- reverse: create index "idx_content_entries_site_type_published_slug" to table: "content_entries"
DROP INDEX "idx_content_entries_site_type_published_slug";
-- reverse: create index "idx_content_entries_scheduled_version" to table: "content_entries"
DROP INDEX "idx_content_entries_scheduled_version";
-- reverse: create index "idx_content_entries_scheduled" to table: "content_entries"
DROP INDEX "idx_content_entries_scheduled";
-- reverse: create index "idx_content_entries_recent" to table: "content_entries"
DROP INDEX "idx_content_entries_recent";
-- reverse: create index "idx_content_entries_published_version" to table: "content_entries"
DROP INDEX "idx_content_entries_published_version";
-- reverse: create index "idx_content_entries_published" to table: "content_entries"
DROP INDEX "idx_content_entries_published";
-- reverse: create index "idx_content_entries_list" to table: "content_entries"
DROP INDEX "idx_content_entries_list";
-- reverse: create index "idx_content_entries_group_locale" to table: "content_entries"
DROP INDEX "idx_content_entries_group_locale";
-- reverse: create index "idx_content_entries_editor" to table: "content_entries"
DROP INDEX "idx_content_entries_editor";
-- reverse: create index "idx_content_entries_draft_version" to table: "content_entries"
DROP INDEX "idx_content_entries_draft_version";
-- reverse: create index "idx_content_entries_author" to table: "content_entries"
DROP INDEX "idx_content_entries_author";
-- reverse: create "content_entries" table
DROP TABLE "content_entries";
-- reverse: create index "idx_backup_runs_retention" to table: "backup_runs"
DROP INDEX "idx_backup_runs_retention";
-- reverse: create index "idx_backup_runs_repository" to table: "backup_runs"
DROP INDEX "idx_backup_runs_repository";
-- reverse: create index "idx_backup_runs_created_at" to table: "backup_runs"
DROP INDEX "idx_backup_runs_created_at";
-- reverse: create index "idx_backup_runs_claim" to table: "backup_runs"
DROP INDEX "idx_backup_runs_claim";
-- reverse: create "backup_runs" table
DROP TABLE "backup_runs";
-- reverse: create index "idx_backup_repositories_location" to table: "backup_repositories"
DROP INDEX "idx_backup_repositories_location";
-- reverse: create "backup_repositories" table
DROP TABLE "backup_repositories";
-- reverse: create index "idx_audit_logs_user" to table: "audit_logs"
DROP INDEX "idx_audit_logs_user";
-- reverse: create index "idx_audit_logs_site" to table: "audit_logs"
DROP INDEX "idx_audit_logs_site";
-- reverse: create index "idx_audit_logs_entity" to table: "audit_logs"
DROP INDEX "idx_audit_logs_entity";
-- reverse: create index "idx_audit_logs_created" to table: "audit_logs"
DROP INDEX "idx_audit_logs_created";
-- reverse: create "audit_logs" table
DROP TABLE "audit_logs";
-- reverse: create index "idx_assets_uploader" to table: "assets"
DROP INDEX "idx_assets_uploader";
-- reverse: create index "idx_assets_site" to table: "assets"
DROP INDEX "idx_assets_site";
-- reverse: create index "idx_assets_folder" to table: "assets"
DROP INDEX "idx_assets_folder";
-- reverse: create index "idx_assets_deletion_queue" to table: "assets"
DROP INDEX "idx_assets_deletion_queue";
-- reverse: create "assets" table
DROP TABLE "assets";
-- reverse: create index "idx_asset_variants_site" to table: "asset_variants"
DROP INDEX "idx_asset_variants_site";
-- reverse: create index "idx_asset_variants_retry" to table: "asset_variants"
DROP INDEX "idx_asset_variants_retry";
-- reverse: create index "idx_asset_variants_ready_name" to table: "asset_variants"
DROP INDEX "idx_asset_variants_ready_name";
-- reverse: create index "idx_asset_variants_job_name" to table: "asset_variants"
DROP INDEX "idx_asset_variants_job_name";
-- reverse: create index "idx_asset_variants_asset" to table: "asset_variants"
DROP INDEX "idx_asset_variants_asset";
-- reverse: create index "idx_asset_variant_deletion_queue" to table: "asset_variants"
DROP INDEX "idx_asset_variant_deletion_queue";
-- reverse: create "asset_variants" table
DROP TABLE "asset_variants";
-- reverse: create index "idx_asset_translations_site_id" to table: "asset_translations"
DROP INDEX "idx_asset_translations_site_id";
-- reverse: create "asset_translations" table
DROP TABLE "asset_translations";
-- reverse: create index "idx_asset_folders_site" to table: "asset_folders"
DROP INDEX "idx_asset_folders_site";
-- reverse: create "asset_folders" table
DROP TABLE "asset_folders";
-- reverse: create index "idx_api_usage_hourly_hour" to table: "api_usage_hourly"
DROP INDEX "idx_api_usage_hourly_hour";
-- reverse: create "api_usage_hourly" table
DROP TABLE "api_usage_hourly";
-- reverse: create index "idx_api_cache_policies_lookup" to table: "api_cache_policies"
DROP INDEX "idx_api_cache_policies_lookup";
-- reverse: create "api_cache_policies" table
DROP TABLE "api_cache_policies";
-- reverse: create index "idx_agent_tokens_hash" to table: "agent_tokens"
DROP INDEX "idx_agent_tokens_hash";
-- reverse: create index "idx_agent_tokens_grant" to table: "agent_tokens"
DROP INDEX "idx_agent_tokens_grant";
-- reverse: create index "idx_agent_tokens_expiry" to table: "agent_tokens"
DROP INDEX "idx_agent_tokens_expiry";
-- reverse: create "agent_tokens" table
DROP TABLE "agent_tokens";
-- reverse: create index "idx_agent_idempotency_keys_created" to table: "agent_idempotency_keys"
DROP INDEX "idx_agent_idempotency_keys_created";
-- reverse: create "agent_idempotency_keys" table
DROP TABLE "agent_idempotency_keys";
-- reverse: create index "idx_agent_grants_user" to table: "agent_grants"
DROP INDEX "idx_agent_grants_user";
-- reverse: create index "idx_agent_grants_revoked" to table: "agent_grants"
DROP INDEX "idx_agent_grants_revoked";
-- reverse: create index "idx_agent_grants_expiry" to table: "agent_grants"
DROP INDEX "idx_agent_grants_expiry";
-- reverse: create index "idx_agent_grants_client" to table: "agent_grants"
DROP INDEX "idx_agent_grants_client";
-- reverse: create "agent_grants" table
DROP TABLE "agent_grants";
-- reverse: create index "idx_agent_grant_sites_site" to table: "agent_grant_sites"
DROP INDEX "idx_agent_grant_sites_site";
-- reverse: create "agent_grant_sites" table
DROP TABLE "agent_grant_sites";
-- reverse: create index "idx_agent_authorizations_user" to table: "agent_authorizations"
DROP INDEX "idx_agent_authorizations_user";
-- reverse: create index "idx_agent_authorizations_grant" to table: "agent_authorizations"
DROP INDEX "idx_agent_authorizations_grant";
-- reverse: create index "idx_agent_authorizations_expiry" to table: "agent_authorizations"
DROP INDEX "idx_agent_authorizations_expiry";
-- reverse: create index "idx_agent_authorizations_code" to table: "agent_authorizations"
DROP INDEX "idx_agent_authorizations_code";
-- reverse: create "agent_authorizations" table
DROP TABLE "agent_authorizations";
DROP EXTENSION IF EXISTS pg_trgm;
