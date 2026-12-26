import { i18n } from '@/i18n';
import { sentenceCase } from '@/lib/format';
import { errorMessage } from '@/lib/utils';

/**
 * The form labels of each built-in plugin's config fields, by plugin ID, so
 * messages about missing fields name them the way the form does.
 */
const CONFIG_FIELD_LABELS: Record<string, Record<string, () => string>> = {
  'email.aws_ses': {
    provider: () => i18n.t('plugins:email.provider'),
    region: () => i18n.t('plugins:email.region'),
    from_email: () => i18n.t('plugins:email.fromEmail'),
    from_name: () => i18n.t('plugins:email.fromName'),
    access_key_id: () => i18n.t('plugins:email.accessKeyId'),
    secret_access_key: () => i18n.t('plugins:email.secretAccessKey'),
    resend_api_key: () => i18n.t('plugins:email.resendApiKey'),
  },
  'ai.openai': {
    api_key: () => i18n.t('plugins:openai.apiKey'),
    model: () => i18n.t('plugins:openai.model'),
  },
};

export const EMAIL_PROVIDERS = {
  aws_ses: {
    name: 'Amazon SES',
    fields: ['region', 'access_key_id', 'secret_access_key'],
  },
  resend: { name: 'Resend', fields: ['resend_api_key'] },
} as const;
export type EmailProvider = keyof typeof EMAIL_PROVIDERS;

/** What a provider picked in the form still needs, before it is saved. */
export function missingEmailFields(
  provider: EmailProvider,
  config: Record<string, unknown> = {},
) {
  return [
    ...EMAIL_PROVIDERS[provider].fields,
    'from_email',
    'from_name',
  ].filter((field) => !config[field] && !config[`${field}_configured`]);
}

export function configFieldList(pluginId: string, fields: string[]) {
  const labels = CONFIG_FIELD_LABELS[pluginId] ?? {};
  return fields
    .map((field) =>
      Object.hasOwn(labels, field)
        ? labels[field]()
        : sentenceCase(field.replaceAll('_', ' ')),
    )
    .join(', ');
}

/** The server lists the missing fields when it refuses incomplete settings. */
export function pluginConfigError(pluginId: string, error: Error) {
  const missing = (error as { details?: { missing?: unknown } }).details
    ?.missing;
  return Array.isArray(missing) && missing.length > 0
    ? i18n.t('plugins:config.missing', {
        fields: configFieldList(pluginId, missing.map(String)),
      })
    : errorMessage(error);
}
