import { EnvelopeSimple } from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { toast } from 'sonner';
import { EMAIL_PLUGIN_ID, useSavePluginConfig } from '@/hooks/usePlugins';
import type { PluginDetail } from '@/lib/api';
import {
  EmailProviderFields,
  emailConfigPayload,
  toEmailDraft,
} from './EmailProviderFields';
import { PluginConfigSection } from './PluginConfigSection';
import { notifyPluginStateSaved } from './PluginStatus';
import { type EmailProvider, pluginConfigError } from './pluginConfigFields';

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
  const [draft, setDraft] = useState(() => toEmailDraft(detail?.global_config));
  const saveConfig = useSavePluginConfig(EMAIL_PLUGIN_ID);
  const ownEmailSites = detail?.own_email_sites ?? [];

  const save = () =>
    saveConfig.mutate(emailConfigPayload(draft), {
      onSuccess: (nextDetail) => {
        setDraft(toEmailDraft(nextDetail.global_config));
        notifyPluginStateSaved(nextDetail, t('config.saved'));
      },
      onError: (error: Error) =>
        toast.error(pluginConfigError(EMAIL_PLUGIN_ID, error)),
    });

  return (
    <PluginConfigSection
      icon={<EnvelopeSimple className="h-4 w-4 text-muted-foreground" />}
      title={t('email.title')}
      loading={loading}
      saving={saveConfig.isPending}
      onSave={save}
    >
      <p className="text-sm text-muted-foreground">
        {t('email.scope')}
        {ownEmailSites.length > 0 && (
          <>
            {' '}
            {t('email.ownSites')}{' '}
            {ownEmailSites.map((site, index) => (
              <span key={site.id}>
                {index > 0 && ', '}
                <Link
                  to={`/sites/${site.id}/email`}
                  className="font-medium text-foreground underline underline-offset-4"
                >
                  {site.name}
                </Link>
              </span>
            ))}
          </>
        )}
      </p>
      <EmailProviderFields
        config={detail?.global_config}
        value={draft}
        onChange={(patch) => {
          setDraft((current) => ({ ...current, ...patch }));
          if (patch.provider) onProviderChange(patch.provider);
        }}
      />
    </PluginConfigSection>
  );
}
