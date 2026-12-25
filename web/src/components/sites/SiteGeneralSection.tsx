import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import {
  describedBy,
  SettingRow,
  SettingsCard,
  SettingsSaveFooter,
} from '@/components/settings/SettingsCard';
import { CopyField } from '@/components/ui/copy-field';
import { Input } from '@/components/ui/input';
import { useUpdateSite } from '@/hooks/useSites';
import type { Site, UpdateSiteInput } from '@/lib/api';
import { errorMessage } from '@/lib/utils';
import { siteDraftKeys, useSiteDraft } from './siteDrafts';

const DETAIL_FIELDS = ['name', 'domain', 'description'] as const;
export const GENERAL_DRAFT_KEYS = siteDraftKeys('general', DETAIL_FIELDS);

export function SiteGeneralSection({ site }: { site: Site }) {
  const { t } = useTranslation('sites');
  const updateSite = useUpdateSite();
  const form = useSiteDraft('general', {
    name: site.name,
    domain: site.domain ?? '',
    description: site.description ?? '',
  });
  const nameError =
    form.values.name.trim() === '' ? t('general.nameRequired') : undefined;

  const save = () => {
    const input: UpdateSiteInput = {};
    for (const field of form.dirtyFields) {
      input[field] = form.values[field].trim();
    }
    updateSite.mutate(
      { siteId: site.id, input },
      {
        onSuccess: () => {
          form.reset();
          toast.success(t('general.saved'));
        },
        onError: (error: Error) => toast.error(errorMessage(error)),
      },
    );
  };

  return (
    <>
      <SettingsCard
        title={t('general.title')}
        description={t('general.description')}
        footer={
          <SettingsSaveFooter
            dirty={form.dirty}
            invalid={Boolean(nameError)}
            saving={updateSite.isPending}
            onSave={save}
            onReset={form.reset}
          />
        }
      >
        <SettingRow
          controlId="site-name"
          label={t('general.name')}
          description={t('general.nameHint')}
          error={form.dirty ? nameError : undefined}
        >
          <Input
            id="site-name"
            className="sm:w-72"
            value={form.values.name}
            onChange={(event) => form.set('name', event.target.value)}
            aria-invalid={form.dirty && nameError ? true : undefined}
            aria-describedby={describedBy('site-name', nameError)}
          />
        </SettingRow>
        <SettingRow
          controlId="site-domain"
          label={t('general.domain')}
          description={t('general.domainHint')}
        >
          <Input
            id="site-domain"
            className="sm:w-72"
            value={form.values.domain}
            onChange={(event) => form.set('domain', event.target.value)}
            placeholder="example.com"
            autoComplete="off"
            spellCheck={false}
            aria-describedby={describedBy('site-domain')}
          />
        </SettingRow>
        <SettingRow
          controlId="site-description"
          label={t('general.descriptionLabel')}
          description={t('general.descriptionHint')}
        >
          <Input
            id="site-description"
            className="sm:w-72"
            value={form.values.description}
            onChange={(event) => form.set('description', event.target.value)}
            aria-describedby={describedBy('site-description')}
          />
        </SettingRow>
      </SettingsCard>

      <SettingsCard
        title={t('general.identifier')}
        description={t('general.identifierHint')}
      >
        <SettingRow
          label={t('general.siteId')}
          description={t('general.siteIdHint')}
        >
          <CopyField
            value={site.id}
            label={t('general.copySiteId')}
            className="sm:w-72"
          />
        </SettingRow>
      </SettingsCard>
    </>
  );
}
