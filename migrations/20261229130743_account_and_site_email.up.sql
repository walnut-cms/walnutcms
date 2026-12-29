-- modify "email_outbox_messages" table
ALTER TABLE "email_outbox_messages" DROP CONSTRAINT "chk_email_outbox_kind", ADD CONSTRAINT "chk_email_outbox_kind" CHECK ((kind)::text = ANY ((ARRAY['password_reset'::character varying, 'email_verification'::character varying, 'account_approved'::character varying, 'user_invited'::character varying, 'site_access_granted'::character varying])::text[]));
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
-- create "site_email_outbox_messages" table
CREATE TABLE "site_email_outbox_messages" (
  "id" uuid NOT NULL DEFAULT gen_random_uuid(),
  "site_id" text NOT NULL,
  "form_id" uuid NULL,
  "kind" character varying(32) NOT NULL,
  "recipients" jsonb NOT NULL DEFAULT '[]',
  "cc" jsonb NOT NULL DEFAULT '[]',
  "bcc" jsonb NOT NULL DEFAULT '[]',
  "reply_to" text NOT NULL DEFAULT '',
  "visitor_inbox" text NOT NULL DEFAULT '',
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
  CONSTRAINT "fk_site_email_outbox_messages_form" FOREIGN KEY ("form_id") REFERENCES "forms" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "fk_site_email_outbox_messages_site" FOREIGN KEY ("site_id") REFERENCES "sites" ("id") ON UPDATE CASCADE ON DELETE CASCADE,
  CONSTRAINT "chk_site_email_outbox_attempts" CHECK (attempts >= 0),
  CONSTRAINT "chk_site_email_outbox_kind" CHECK ((kind)::text = ANY ((ARRAY['form_notification'::character varying, 'form_reply'::character varying])::text[])),
  CONSTRAINT "chk_site_email_outbox_status" CHECK ((status)::text = ANY ((ARRAY['pending'::character varying, 'sending'::character varying, 'sent'::character varying, 'failed'::character varying])::text[]))
);
-- create index "idx_site_email_outbox_due" to table: "site_email_outbox_messages"
CREATE INDEX "idx_site_email_outbox_due" ON "site_email_outbox_messages" ("status", "next_attempt_at");
-- create index "idx_site_email_outbox_finished" to table: "site_email_outbox_messages"
CREATE INDEX "idx_site_email_outbox_finished" ON "site_email_outbox_messages" ("finished_at");
-- create index "idx_site_email_outbox_form" to table: "site_email_outbox_messages"
CREATE INDEX "idx_site_email_outbox_form" ON "site_email_outbox_messages" ("form_id");
-- create index "idx_site_email_outbox_site_kind" to table: "site_email_outbox_messages"
CREATE INDEX "idx_site_email_outbox_site_kind" ON "site_email_outbox_messages" ("site_id", "kind", "created_at" DESC);
