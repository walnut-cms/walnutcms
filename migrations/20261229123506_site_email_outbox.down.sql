-- reverse: create index "idx_site_email_outbox_site_kind" to table: "site_email_outbox_messages"
DROP INDEX "idx_site_email_outbox_site_kind";
-- reverse: create index "idx_site_email_outbox_form" to table: "site_email_outbox_messages"
DROP INDEX "idx_site_email_outbox_form";
-- reverse: create index "idx_site_email_outbox_finished" to table: "site_email_outbox_messages"
DROP INDEX "idx_site_email_outbox_finished";
-- reverse: create index "idx_site_email_outbox_due" to table: "site_email_outbox_messages"
DROP INDEX "idx_site_email_outbox_due";
-- reverse: create "site_email_outbox_messages" table
DROP TABLE "site_email_outbox_messages";
-- reverse: modify "email_outbox_messages" table
ALTER TABLE "email_outbox_messages" ADD COLUMN "reply_to" text NOT NULL DEFAULT '', ADD COLUMN "bcc" jsonb NOT NULL DEFAULT '[]', ADD COLUMN "cc" jsonb NOT NULL DEFAULT '[]', ADD COLUMN "more_recipients" jsonb NOT NULL DEFAULT '[]', ADD COLUMN "form_id" uuid NULL, ADD COLUMN "site_id" text NULL, ALTER COLUMN "user_id" DROP NOT NULL, DROP CONSTRAINT "chk_email_outbox_kind", ADD CONSTRAINT "chk_email_outbox_kind" CHECK ((kind)::text = ANY (ARRAY[('password_reset'::character varying)::text, ('email_verification'::character varying)::text, ('account_approved'::character varying)::text, ('user_invited'::character varying)::text, ('site_access_granted'::character varying)::text, ('form_notification'::character varying)::text, ('form_reply'::character varying)::text])), ADD CONSTRAINT "chk_email_outbox_owner" CHECK (num_nonnulls(user_id, site_id) = 1);
