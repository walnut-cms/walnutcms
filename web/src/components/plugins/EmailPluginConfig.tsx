import { EnvelopeSimple } from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { useSavePluginConfig } from '@/hooks/usePlugins';
import type { PluginDetail } from '@/lib/api';
import { errorMessage } from '@/lib/utils';
import { PluginConfigField, PluginConfigSection } from './PluginConfigSection';
import { notifyPluginStateSaved } from './PluginStatus';

type EmailConfigDraft = {
  region: string;
  from_email: string;
  from_name: string;
  reply_to_email: string;
  access_key_id_configured: boolean;
  secret_access_key_configured: boolean;
  access_key_id: string;
  secret_access_key: string;
};

/** Stored credentials are never returned; the draft starts them blank. */
function toDraft(detail: PluginDetail | undefined): EmailConfigDraft {
  const config = detail?.global_config ?? {};
  return {
    region: String(config.region ?? ''),
    from_email: String(config.from_email ?? ''),
    from_name: String(config.from_name ?? ''),
    reply_to_email: String(config.reply_to_email ?? ''),
    access_key_id_configured: Boolean(config.access_key_id_configured),
    secret_access_key_configured: Boolean(config.secret_access_key_configured),
    access_key_id: '',
    secret_access_key: '',
  };
}

export function EmailPluginConfig({
  detail,
  loading,
}: {
  detail: PluginDetail | undefined;
  loading: boolean;
}) {
  const { t } = useTranslation('plugins');
  const keepStored = t('config.keepStoredCredential');
  const configured = t('config.credentialConfigured');
  const [draft, setDraft] = useState(() => toDraft(detail));
  const saveConfig = useSavePluginConfig('email.aws_ses');

  const patch = (next: Partial<EmailConfigDraft>) =>
    setDraft((current) => ({ ...current, ...next }));

  const save = () =>
    saveConfig.mutate(
      {
        region: draft.region,
        from_email: draft.from_email,
        from_name: draft.from_name,
        reply_to_email: draft.reply_to_email,
        access_key_id: draft.access_key_id,
        secret_access_key: draft.secret_access_key,
      },
      {
        onSuccess: (nextDetail) => {
          setDraft(toDraft(nextDetail));
          notifyPluginStateSaved(nextDetail, t('config.saved'));
        },
        onError: (error: Error) => toast.error(errorMessage(error)),
      },
    );

  return (
    <PluginConfigSection
      icon={<EnvelopeSimple className="h-4 w-4 text-muted-foreground" />}
      title={t('email.title')}
      loading={loading}
      saving={saveConfig.isPending}
      onSave={save}
    >
      <div className="grid gap-4 sm:grid-cols-2">
        <PluginConfigField
          id="aws-region"
          label={t('email.region')}
          value={draft.region}
          onChange={(event) => patch({ region: event.target.value })}
          placeholder="us-east-1"
        />
        <PluginConfigField
          id="from-email"
          label={t('email.fromEmail')}
          value={draft.from_email}
          onChange={(event) => patch({ from_email: event.target.value })}
          placeholder="noreply@example.com"
        />
      </div>

      <div className="grid gap-4 sm:grid-cols-2">
        <PluginConfigField
          id="from-name"
          label={t('email.fromName')}
          value={draft.from_name}
          onChange={(event) => patch({ from_name: event.target.value })}
          placeholder="WalnutCMS"
        />
        <PluginConfigField
          id="reply-to-email"
          label={t('email.replyTo')}
          value={draft.reply_to_email}
          onChange={(event) => patch({ reply_to_email: event.target.value })}
          placeholder="support@example.com"
        />
      </div>

      <div className="grid gap-4 sm:grid-cols-2">
        <PluginConfigField
          id="aws-access-key-id"
          label={t('email.accessKeyId')}
          type="password"
          value={draft.access_key_id}
          onChange={(event) => patch({ access_key_id: event.target.value })}
          placeholder={draft.access_key_id_configured ? keepStored : 'AKIA...'}
          hint={draft.access_key_id_configured && configured}
        />
        <PluginConfigField
          id="aws-secret-access-key"
          label={t('email.secretAccessKey')}
          type="password"
          value={draft.secret_access_key}
          onChange={(event) => patch({ secret_access_key: event.target.value })}
          placeholder={
            draft.secret_access_key_configured
              ? keepStored
              : t('email.secretPlaceholder')
          }
          hint={draft.secret_access_key_configured && configured}
        />
      </div>
    </PluginConfigSection>
  );
}
