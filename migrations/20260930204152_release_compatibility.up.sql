-- create "data_migration_progress" table
CREATE TABLE "data_migration_progress" (
  "id" character varying(128) NOT NULL,
  "status" text NOT NULL,
  "checkpoint" jsonb NOT NULL DEFAULT '{}',
  "processed_rows" bigint NOT NULL DEFAULT 0,
  "updated_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_data_migration_progress_status" CHECK (status = ANY (ARRAY['running'::text, 'applied'::text, 'failed'::text, 'needs_repair'::text]))
);
-- create "migration_attempts" table
CREATE TABLE "migration_attempts" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "migration_id" bigint NOT NULL,
  "sha256" character(64) NOT NULL,
  "status" text NOT NULL,
  "runner_release" text NOT NULL,
  "operation_id" text NOT NULL DEFAULT '',
  "error_message" text NOT NULL DEFAULT '',
  "started_at" timestamptz NOT NULL DEFAULT now(),
  "completed_at" timestamptz NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "chk_migration_attempts_status" CHECK (status = ANY (ARRAY['running'::text, 'applied'::text, 'failed'::text, 'needs_repair'::text]))
);
-- create index "idx_migration_attempts_migration" to table: "migration_attempts"
CREATE INDEX "idx_migration_attempts_migration" ON "migration_attempts" ("migration_id");
-- create "migration_receipts" table
CREATE TABLE "migration_receipts" (
  "migration_id" bigint NOT NULL,
  "sha256" character(64) NOT NULL,
  "runner_release" text NOT NULL,
  "operation_id" text NOT NULL DEFAULT '',
  "schema_contract" bigint NOT NULL,
  "applied_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("migration_id")
);
-- create "schema_compatibility_states" table
CREATE TABLE "schema_compatibility_states" (
  "id" character varying(32) NOT NULL,
  "database_id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "timeline_id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "schema_contract" bigint NOT NULL DEFAULT 1,
  "active_data_capabilities" jsonb NOT NULL DEFAULT '[]',
  "required_reader_capabilities" jsonb NOT NULL DEFAULT '[]',
  "required_writer_capabilities" jsonb NOT NULL DEFAULT '[]',
  "active_features" jsonb NOT NULL DEFAULT '[]',
  "rollback_floor_migration" bigint NOT NULL DEFAULT 0,
  "controller_release_version" character varying(64) NOT NULL DEFAULT '',
  "controller_build_commit" character varying(128) NOT NULL DEFAULT '',
  "controller_operation_id" character varying(64) NOT NULL DEFAULT '',
  "generation" bigint NOT NULL DEFAULT 1,
  "updated_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("id")
);
-- create "trusted_release_manifests" table
CREATE TABLE "trusted_release_manifests" (
  "release_version" character varying(64) NOT NULL,
  "manifest_body" text NOT NULL,
  "manifest_signature" text NOT NULL,
  "compatibility_body" text NOT NULL,
  "installed_at" timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY ("release_version")
);
