import { Trans, useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { toast } from 'sonner';
import {
  SettingsCard,
  SettingsSaveFooter,
  SwitchRow,
} from '@/components/settings/SettingsCard';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { useUpdateSite } from '@/hooks/useSites';
import type { Site, UpdateSiteInput } from '@/lib/api';
import { errorMessage } from '@/lib/utils';
import { siteDraftKeys, useSiteDraft } from './siteDrafts';

const AGENT_FIELDS = ['access', 'publish'] as const;
export const AGENT_DRAFT_KEYS = siteDraftKeys('agents', AGENT_FIELDS);

export function SiteAIAppsSection({ site }: { site: Site }) {
  const { t } = useTranslation('sites');
  const updateSite = useUpdateSite();
  const { confirmDelete, dialog } = useConfirmDelete();
  const form = useSiteDraft('agents', {
    access: site.agent_access_enabled,
    publish: site.agent_publish_enabled,
  });

  const save = async () => {
    const input: UpdateSiteInput = {};
    if (form.dirtyFields.includes('access')) {
      input.agent_access_enabled = form.values.access;
    }
    if (form.dirtyFields.includes('publish')) {
      input.agent_publish_enabled = form.values.publish;
      if (form.values.publish) {
        const confirmed = await confirmDelete({
          title: t('aiApps.confirmTitle'),
          description: t('aiApps.confirmDescription'),
          confirmLabel: t('aiApps.confirmLabel'),
        });
        if (!confirmed) return;
      }
    }
    updateSite.mutate(
      { siteId: site.id, input },
      {
        onSuccess: () => {
          form.reset();
          toast.success(t('aiApps.saved'));
        },
        onError: (error: Error) => toast.error(errorMessage(error)),
      },
    );
  };

  return (
    <SettingsCard
      title={t('aiApps.title')}
      description={
        <Trans
          t={t}
          i18nKey="aiApps.description"
          components={{
            anchor: (
              <Link
                to="/settings/ai-apps"
                className="font-medium text-foreground underline underline-offset-4"
              />
            ),
          }}
        />
      }
      footer={
        <SettingsSaveFooter
          dirty={form.dirty}
          saving={updateSite.isPending}
          onSave={() => void save()}
          onReset={form.reset}
          note={t('aiApps.note')}
        />
      }
    >
      <SwitchRow
        id="site-agent-access"
        label={t('aiApps.allow')}
        description={t('aiApps.allowHint')}
        checked={form.values.access}
        onChange={(value) => form.set('access', value)}
      />
      <SwitchRow
        id="site-agent-publish"
        label={t('aiApps.publish')}
        description={t('aiApps.publishHint')}
        checked={form.values.publish}
        onChange={(value) => form.set('publish', value)}
        disabled={!form.values.access}
      />
      {dialog}
    </SettingsCard>
  );
}
