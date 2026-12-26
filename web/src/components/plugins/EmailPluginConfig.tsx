import { EnvelopeSimple } from '@phosphor-icons/react';
import { type ComponentProps, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Label } from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { EMAIL_PLUGIN_ID, useSavePluginConfig } from '@/hooks/usePlugins';
import type { PluginDetail } from '@/lib/api';
import { PluginConfigField, PluginConfigSection } from './PluginConfigSection';
import { notifyPluginStateSaved } from './PluginStatus';
import {
  EMAIL_PROVIDERS,
  type EmailProvider,
  pluginConfigError,
} from './pluginConfigFields';

type EmailConfigDraft = {
  provider: EmailProvider;
  region: string;
  from_email: string;
  from_name: string;
  reply_to_email: string;
  access_key_id: string;
  secret_access_key: string;
  resend_api_key: string;
};

/** Stored credentials are never returned; the draft starts them blank. */
function toDraft(detail: PluginDetail | undefined): EmailConfigDraft {
  const config = detail?.global_config ?? {};
  return {
    provider: config.provider === 'resend' ? 'resend' : 'aws_ses',
    region: String(config.region ?? ''),
    from_email: String(config.from_email ?? ''),
    from_name: String(config.from_name ?? ''),
    reply_to_email: String(config.reply_to_email ?? ''),
    access_key_id: '',
    secret_access_key: '',
    resend_api_key: '',
  };
}

export function EmailPluginConfig({
  detail,
  loading,
  onProviderChange,
}: {
  detail: PluginDetail | undefined;
  loading: boolean;
  onProviderChange: (provider: EmailProvider) => void;
}) {
  const { t } = useTranslation('plugins');
  const [draft, setDraft] = useState(() => toDraft(detail));
  const saveConfig = useSavePluginConfig(EMAIL_PLUGIN_ID);

  const patch = (next: Partial<EmailConfigDraft>) =>
    setDraft((current) => ({ ...current, ...next }));

  const save = () => {
    const providerSettings =
      draft.provider === 'resend'
        ? { resend_api_key: draft.resend_api_key }
        : {
            region: draft.region,
            access_key_id: draft.access_key_id,
            secret_access_key: draft.secret_access_key,
          };
    saveConfig.mutate(
      {
        provider: draft.provider,
        from_email: draft.from_email,
        from_name: draft.from_name,
        reply_to_email: draft.reply_to_email,
        ...providerSettings,
      },
      {
        onSuccess: (nextDetail) => {
          setDraft(toDraft(nextDetail));
          notifyPluginStateSaved(nextDetail, t('config.saved'));
        },
        onError: (error: Error) =>
          toast.error(pluginConfigError(EMAIL_PLUGIN_ID, error)),
      },
    );
  };

  const credential = (
    field: 'access_key_id' | 'secret_access_key' | 'resend_api_key',
    placeholder: string,
  ): Pick<
    ComponentProps<typeof PluginConfigField>,
    'type' | 'value' | 'onChange' | 'placeholder' | 'hint' | 'required'
  > => {
    const configured = Boolean(detail?.global_config?.[`${field}_configured`]);
    return {
      type: 'password',
      value: draft[field],
      onChange: (event) => patch({ [field]: event.target.value }),
      placeholder: configured ? t('config.keepStoredCredential') : placeholder,
      hint: configured && t('config.credentialConfigured'),
      required: !configured,
    };
  };

  return (
    <PluginConfigSection
      icon={<EnvelopeSimple className="h-4 w-4 text-muted-foreground" />}
      title={t('email.title')}
      loading={loading}
      saving={saveConfig.isPending}
      onSave={save}
    >
      <div className="grid gap-4 sm:grid-cols-2">
        <div className="grid content-start gap-1.5">
          <Label htmlFor="email-provider">{t('email.provider')}</Label>
          <Select
            value={draft.provider}
            onValueChange={(provider: EmailProvider) => {
              patch({ provider });
              onProviderChange(provider);
            }}
          >
            <SelectTrigger id="email-provider" className="w-full">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {Object.entries(EMAIL_PROVIDERS).map(([value, { name }]) => (
                <SelectItem key={value} value={value}>
                  {name}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </div>
        {draft.provider === 'resend' ? (
          <PluginConfigField
            id="resend-api-key"
            label={t('email.resendApiKey')}
            {...credential('resend_api_key', 're_...')}
          />
        ) : (
          <>
            <PluginConfigField
              id="aws-region"
              required
              label={t('email.region')}
              value={draft.region}
              onChange={(event) => patch({ region: event.target.value })}
              placeholder="us-east-1"
            />
            <PluginConfigField
              id="aws-access-key-id"
              label={t('email.accessKeyId')}
              {...credential('access_key_id', 'AKIA...')}
            />
            <PluginConfigField
              id="aws-secret-access-key"
              label={t('email.secretAccessKey')}
              {...credential('secret_access_key', t('email.secretPlaceholder'))}
            />
          </>
        )}
        <PluginConfigField
          id="from-email"
          required
          label={t('email.fromEmail')}
          value={draft.from_email}
          onChange={(event) => patch({ from_email: event.target.value })}
          placeholder="noreply@example.com"
        />
        <PluginConfigField
          id="from-name"
          required
          label={t('email.fromName')}
          value={draft.from_name}
          onChange={(event) => patch({ from_name: event.target.value })}
          placeholder="WalnutCMS"
        />
        <PluginConfigField
          id="reply-to-email"
          optional
          label={t('email.replyTo')}
          value={draft.reply_to_email}
          onChange={(event) => patch({ reply_to_email: event.target.value })}
          placeholder="support@example.com"
        />
      </div>
    </PluginConfigSection>
  );
}
