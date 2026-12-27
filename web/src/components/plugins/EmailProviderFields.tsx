import type { ComponentProps } from 'react';
import { useTranslation } from 'react-i18next';
import { Label } from '@/components/ui/label';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { PluginConfigField } from './PluginConfigSection';
import { EMAIL_PROVIDERS, type EmailProvider } from './pluginConfigFields';

/** An email setup being edited: the system one, or a site's own. */
export type EmailConfigDraft = {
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
export function toEmailDraft(
  config: Record<string, unknown> = {},
): EmailConfigDraft {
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

/** What to save: only the picked provider's settings. */
export function emailConfigPayload(draft: EmailConfigDraft) {
  return {
    provider: draft.provider,
    from_email: draft.from_email,
    from_name: draft.from_name,
    reply_to_email: draft.reply_to_email,
    ...(draft.provider === 'resend'
      ? { resend_api_key: draft.resend_api_key }
      : {
          region: draft.region,
          access_key_id: draft.access_key_id,
          secret_access_key: draft.secret_access_key,
        }),
  };
}

export function EmailProviderFields({
  config = {},
  value,
  onChange,
}: {
  /** The saved setup, which tells which credentials are stored. */
  config: Record<string, unknown> | undefined;
  value: EmailConfigDraft;
  onChange: (patch: Partial<EmailConfigDraft>) => void;
}) {
  const { t } = useTranslation('plugins');

  const credential = (
    field: 'access_key_id' | 'secret_access_key' | 'resend_api_key',
    placeholder: string,
  ): Pick<
    ComponentProps<typeof PluginConfigField>,
    'type' | 'value' | 'onChange' | 'placeholder' | 'hint' | 'required'
  > => {
    const configured = Boolean(config[`${field}_configured`]);
    return {
      type: 'password',
      value: value[field],
      onChange: (event) => onChange({ [field]: event.target.value }),
      placeholder: configured ? t('config.keepStoredCredential') : placeholder,
      hint: configured && t('config.credentialConfigured'),
      required: !configured,
    };
  };

  return (
    <div className="grid gap-4 sm:grid-cols-2">
      <div className="grid content-start gap-1.5">
        <Label htmlFor="email-provider">{t('email.provider')}</Label>
        <Select
          value={value.provider}
          onValueChange={(provider: EmailProvider) => onChange({ provider })}
        >
          <SelectTrigger id="email-provider" className="w-full">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            {Object.entries(EMAIL_PROVIDERS).map(([id, { name }]) => (
              <SelectItem key={id} value={id}>
                {name}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>
      {value.provider === 'resend' ? (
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
            value={value.region}
            onChange={(event) => onChange({ region: event.target.value })}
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
        value={value.from_email}
        onChange={(event) => onChange({ from_email: event.target.value })}
        placeholder="noreply@example.com"
      />
      <PluginConfigField
        id="from-name"
        required
        label={t('email.fromName')}
        value={value.from_name}
        onChange={(event) => onChange({ from_name: event.target.value })}
        placeholder="WalnutCMS"
      />
      <PluginConfigField
        id="reply-to-email"
        optional
        label={t('email.replyTo')}
        value={value.reply_to_email}
        onChange={(event) => onChange({ reply_to_email: event.target.value })}
        placeholder="support@example.com"
      />
    </div>
  );
}
