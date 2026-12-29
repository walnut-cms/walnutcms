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
-- reverse: create index "idx_form_email_recipients_user_id" to table: "form_email_recipients"
DROP INDEX "idx_form_email_recipients_user_id";
-- reverse: create index "idx_form_email_recipients_role_key" to table: "form_email_recipients"
DROP INDEX "idx_form_email_recipients_role_key";
-- reverse: create index "idx_form_email_recipients_form" to table: "form_email_recipients"
DROP INDEX "idx_form_email_recipients_form";
-- reverse: create "form_email_recipients" table
DROP TABLE "form_email_recipients";
-- reverse: create "form_email_settings" table
DROP TABLE "form_email_settings";
-- reverse: modify "email_outbox_messages" table
ALTER TABLE "email_outbox_messages" DROP CONSTRAINT "chk_email_outbox_kind", ADD CONSTRAINT "chk_email_outbox_kind" CHECK ((kind)::text = ANY (ARRAY[('password_reset'::character varying)::text, ('email_verification'::character varying)::text, ('account_approved'::character varying)::text]));
