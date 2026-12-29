-- hand-written: only builds from before the first release with site email queued rows without a user
DELETE FROM "email_outbox_messages" WHERE "user_id" IS NULL;
-- modify "email_outbox_messages" table
ALTER TABLE "email_outbox_messages" DROP CONSTRAINT "chk_email_outbox_owner", DROP CONSTRAINT "chk_email_outbox_kind", ADD CONSTRAINT "chk_email_outbox_kind" CHECK ((kind)::text = ANY ((ARRAY['password_reset'::character varying, 'email_verification'::character varying, 'account_approved'::character varying, 'user_invited'::character varying, 'site_access_granted'::character varying])::text[])), ALTER COLUMN "user_id" SET NOT NULL, DROP COLUMN "site_id", DROP COLUMN "form_id", DROP COLUMN "more_recipients", DROP COLUMN "cc", DROP COLUMN "bcc", DROP COLUMN "reply_to";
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
