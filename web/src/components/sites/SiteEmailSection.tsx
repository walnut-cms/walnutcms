import { PaperPlaneTilt, WarningCircle } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { toast } from 'sonner';
import {
  EmailProviderFields,
  emailConfigPayload,
  toEmailDraft,
} from '@/components/plugins/EmailProviderFields';
import {
  configFieldList,
  pluginConfigError,
} from '@/components/plugins/pluginConfigFields';
import {
  describedBy,
  SettingRow,
  SettingsCard,
  SettingsSaveFooter,
} from '@/components/settings/SettingsCard';
import { Button } from '@/components/ui/button';
import { Notice } from '@/components/ui/notice';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Skeleton } from '@/components/ui/skeleton';
import { EMAIL_PLUGIN_ID, useCanManagePlugins } from '@/hooks/usePlugins';
import {
  useSiteEmail,
  useTestSiteEmail,
  useUpdateSiteEmail,
} from '@/hooks/useSiteEmail';
import type { Site, SiteEmailSettings } from '@/lib/api';
import { formatRelativeTime } from '@/lib/format';
import { errorMessage } from '@/lib/utils';
import { siteDraftKeys, useSiteDraft } from './siteDrafts';

export const EMAIL_DRAFT_KEYS = siteDraftKeys('email', [
  'use_own',
  ...Object.keys(toEmailDraft()),
]);

export function SiteEmailSection({ site }: { site: Site }) {
  const { t } = useTranslation('sites');
  const { data: settings, isError } = useSiteEmail(site.id);
  if (settings) return <SiteEmailForm site={site} settings={settings} />;
  if (isError) {
    return (
      <Notice tone="danger">
        <WarningCircle />
        {t('email.loadFailed')}
      </Notice>
    );
  }
  return <Skeleton className="h-28 w-full rounded-xl" />;
}

function SiteEmailForm({
  site,
  settings,
}: {
  site: Site;
  settings: SiteEmailSettings;
}) {
  const { t } = useTranslation(['sites', 'plugins']);
  const canManagePlugins = useCanManagePlugins();
  const update = useUpdateSiteEmail(site.id);
  const test = useTestSiteEmail(site.id);
  const saved = toEmailDraft(settings.config);
  const form = useSiteDraft('email', {
    ...saved,
    from_name: saved.from_name || site.name,
    use_own: settings.use_own,
  });
  const { use_own: useOwn, ...draft } = form.values;
  const { available, config_status: status, last_failure: failure } = settings;

  const save = () =>
    update.mutate(
      useOwn
        ? { use_own: true, ...emailConfigPayload(draft) }
        : { use_own: false },
      {
        onSuccess: () => {
          form.reset();
          toast.success(t('email.saved'));
        },
        onError: (error: Error) =>
          toast.error(pluginConfigError(EMAIL_PLUGIN_ID, error)),
      },
    );
  const sendTest = () =>
    test.mutate(undefined, {
      onSuccess: ({ sent_to }) =>
        toast.success(t('email.testSent', { address: sent_to })),
      onError: (error: Error) => toast.error(errorMessage(error)),
    });

  return (
    <div className="space-y-4">
      {!available && (
        <Notice tone="warning">
          <WarningCircle />
          <p>
            {t('email.off')}{' '}
            {canManagePlugins ? (
              <Link
                to="/plugins"
                className="font-medium underline underline-offset-4"
              >
                {t('email.turnOn')}
              </Link>
            ) : (
              t('email.askAdmin')
            )}
          </p>
        </Notice>
      )}
      {settings.use_own && !status.is_configured && (
        <Notice tone="warning">
          <WarningCircle />
          <p>
            {t('email.incomplete', {
              fields: configFieldList(EMAIL_PLUGIN_ID, status.missing),
            })}
          </p>
        </Notice>
      )}
      {failure && (
        <Notice tone="danger">
          <WarningCircle />
          <div className="min-w-0">
            <p>{t('email.failed', { time: formatRelativeTime(failure.at) })}</p>
            <p className="mt-0.5 wrap-anywhere text-foreground">
              {failure.message}
            </p>
          </div>
        </Notice>
      )}
      {available && !useOwn && settings.auto_replies && (
        <Notice>
          <PaperPlaneTilt />
          <p>{t('email.recommendOwn')}</p>
        </Notice>
      )}
      <SettingsCard
        title={t('email.title')}
        description={t('email.description')}
        footer={
          <SettingsSaveFooter
            dirty={form.dirty}
            saving={update.isPending}
            onSave={save}
            onReset={form.reset}
          >
            <Button
              variant="outline"
              size="sm"
              onClick={sendTest}
              disabled={form.dirty || !available || test.isPending}
            >
              <PaperPlaneTilt />
              {t('email.sendTest')}
            </Button>
          </SettingsSaveFooter>
        }
      >
        <SettingRow
          controlId="send-with"
          label={t('email.sendWith')}
          description={
            useOwn
              ? t('email.ownHint')
              : available
                ? t('email.systemHint', {
                    name: site.name,
                    address: settings.system_from_email,
                  })
                : undefined
          }
        >
          <Select
            value={useOwn ? 'own' : 'system'}
            onValueChange={(value) => {
              // Settings that are no longer on screen leave no unsaved edits.
              form.reset();
              form.set('use_own', value === 'own');
            }}
            disabled={!available && !useOwn}
          >
            <SelectTrigger
              id="send-with"
              className="w-full sm:w-60"
              aria-describedby={describedBy('send-with')}
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="system">{t('email.system')}</SelectItem>
              <SelectItem value="own">{t('email.own')}</SelectItem>
            </SelectContent>
          </Select>
        </SettingRow>
        {useOwn && (
          <div className="px-5 py-5 sm:px-6">
            <EmailProviderFields
              config={settings.config}
              value={draft}
              onChange={form.patch}
            />
          </div>
        )}
      </SettingsCard>
    </div>
  );
}
