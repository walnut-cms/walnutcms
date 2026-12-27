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
-- reverse: create index "idx_email_outbox_site_kind" to table: "email_outbox_messages"
DROP INDEX "idx_email_outbox_site_kind";
-- reverse: create index "idx_email_outbox_form" to table: "email_outbox_messages"
DROP INDEX "idx_email_outbox_form";
-- reverse: modify "email_outbox_messages" table
ALTER TABLE "email_outbox_messages" DROP CONSTRAINT "fk_email_outbox_messages_site", DROP CONSTRAINT "fk_email_outbox_messages_form", DROP COLUMN "reply_to", DROP COLUMN "bcc", DROP COLUMN "cc", DROP COLUMN "more_recipients", DROP COLUMN "form_id", DROP COLUMN "site_id", ALTER COLUMN "user_id" SET NOT NULL, DROP CONSTRAINT "chk_email_outbox_owner", DROP CONSTRAINT "chk_email_outbox_kind", ADD CONSTRAINT "chk_email_outbox_kind" CHECK ((kind)::text = ANY (ARRAY[('password_reset'::character varying)::text, ('email_verification'::character varying)::text, ('account_approved'::character varying)::text, ('user_invited'::character varying)::text, ('site_access_granted'::character varying)::text]));
