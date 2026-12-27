-- modify "email_outbox_messages" table
ALTER TABLE "email_outbox_messages" DROP CONSTRAINT "chk_email_outbox_kind", ADD CONSTRAINT "chk_email_outbox_kind" CHECK ((kind)::text = ANY ((ARRAY['password_reset'::character varying, 'email_verification'::character varying, 'account_approved'::character varying, 'user_invited'::character varying, 'site_access_granted'::character varying])::text[]));
