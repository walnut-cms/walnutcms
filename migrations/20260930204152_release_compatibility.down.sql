-- reverse: create "trusted_release_manifests" table
DROP TABLE "trusted_release_manifests";
-- reverse: create "schema_compatibility_states" table
DROP TABLE "schema_compatibility_states";
-- reverse: create "migration_receipts" table
DROP TABLE "migration_receipts";
-- reverse: create index "idx_migration_attempts_migration" to table: "migration_attempts"
DROP INDEX "idx_migration_attempts_migration";
-- reverse: create "migration_attempts" table
DROP TABLE "migration_attempts";
-- reverse: create "data_migration_progress" table
DROP TABLE "data_migration_progress";
