-- modify "email_outbox_messages" table
ALTER TABLE "email_outbox_messages" DROP CONSTRAINT "chk_email_outbox_kind", ADD CONSTRAINT "chk_email_outbox_kind" CHECK ((kind)::text = ANY ((ARRAY['password_reset'::character varying, 'email_verification'::character varying, 'account_approved'::character varying, 'user_invited'::character varying, 'site_access_granted'::character varying, 'form_notification'::character varying, 'form_reply'::character varying])::text[])), ADD CONSTRAINT "chk_email_outbox_owner" CHECK (num_nonnulls(user_id, site_id) = 1), ALTER COLUMN "user_id" DROP NOT NULL, ADD COLUMN "site_id" text NULL, ADD COLUMN "form_id" uuid NULL, ADD COLUMN "more_recipients" jsonb NOT NULL DEFAULT '[]', ADD COLUMN "cc" jsonb NOT NULL DEFAULT '[]', ADD COLUMN "bcc" jsonb NOT NULL DEFAULT '[]', ADD COLUMN "reply_to" text NOT NULL DEFAULT '', ADD CONSTRAINT "fk_email_outbox_messages_form" FOREIGN KEY ("form_id") REFERENCES "forms" ("id") ON UPDATE CASCADE ON DELETE CASCADE, ADD CONSTRAINT "fk_email_outbox_messages_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE;
-- create index "idx_email_outbox_form" to table: "email_outbox_messages"
CREATE INDEX "idx_email_outbox_form" ON "email_outbox_messages" ("form_id");
-- create index "idx_email_outbox_site_kind" to table: "email_outbox_messages"
CREATE INDEX "idx_email_outbox_site_kind" ON "email_outbox_messages" ("site_id", "kind", "created_at" DESC);
-- create "form_email_settings" table
CREATE TABLE "form_email_settings" (
  "form_id" uuid NOT NULL,
  "notify_enabled" boolean NOT NULL,
  "notify_subject" text NOT NULL DEFAULT '',
  "notify_include_answers" boolean NOT NULL,
  "reply_enabled" boolean NOT NULL,
  "reply_field" text NOT NULL DEFAULT '',
  "reply_to_address" text NOT NULL DEFAULT '',
  "reply_subject" text NOT NULL DEFAULT '',
  "reply_body" jsonb NOT NULL DEFAULT '{}',
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("form_id"),
  CONSTRAINT "fk_form_email_settings_form" FOREIGN KEY ("form_id") REFERENCES "forms" ("id") ON UPDATE CASCADE ON DELETE CASCADE
);
-- create "form_email_recipients" table
CREATE TABLE "form_email_recipients" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "form_id" uuid NOT NULL,
  "field" character varying(3) NOT NULL,
  "position" bigint NOT NULL,
  "role_key" text NULL,
  "user_id" uuid NULL,
  "address" text NULL,
  PRIMARY KEY ("id"),
  CONSTRAINT "fk_form_email_recipients_role" FOREIGN KEY ("role_key") REFERENCES "roles" ("key") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "fk_form_email_recipients_user" FOREIGN KEY ("user_id") REFERENCES "users" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "fk_form_email_settings_recipients" FOREIGN KEY ("form_id") REFERENCES "form_email_settings" ("form_id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "chk_form_email_recipients_field" CHECK ((field)::text = ANY ((ARRAY['to'::character varying, 'cc'::character varying, 'bcc'::character varying])::text[])),
  CONSTRAINT "chk_form_email_recipients_target" CHECK (num_nonnulls(role_key, user_id, address) = 1)
);
-- create index "idx_form_email_recipients_form" to table: "form_email_recipients"
CREATE INDEX "idx_form_email_recipients_form" ON "form_email_recipients" ("form_id", "position");
-- create index "idx_form_email_recipients_role_key" to table: "form_email_recipients"
CREATE INDEX "idx_form_email_recipients_role_key" ON "form_email_recipients" ("role_key");
-- create index "idx_form_email_recipients_user_id" to table: "form_email_recipients"
CREATE INDEX "idx_form_email_recipients_user_id" ON "form_email_recipients" ("user_id");
