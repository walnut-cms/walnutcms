import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import {
  StorageProviderFields,
  storageUpdatePayload,
} from '@/components/StorageProviderFields';
import {
  SettingsCard,
  SettingsSaveFooter,
} from '@/components/settings/SettingsCard';
import { useUpdateSite } from '@/hooks/useSites';
import type { Site, SiteStorageFields } from '@/lib/api';
import { errorMessage } from '@/lib/utils';
import { siteDraftKeys, useSiteDraft } from './siteDrafts';

/** The stored storage settings. Secrets are write-only, so they start blank. */
function savedStorage(site: Site): Required<SiteStorageFields> {
  return {
    storage_provider: site.storage_provider || 'r2',
    r2_bucket: site.r2_bucket ?? '',
    r2_endpoint: site.r2_endpoint ?? '',
    r2_public_url: site.r2_public_url ?? '',
    r2_access_key: '',
    r2_secret_key: '',
    s3_bucket: site.s3_bucket ?? '',
    s3_region: site.s3_region ?? '',
    s3_endpoint: site.s3_endpoint ?? '',
    s3_is_private: site.s3_is_private ?? false,
    cloudfront_url: site.cloudfront_url ?? '',
    s3_access_key: '',
    s3_secret_key: '',
  };
}

const STORAGE_FIELDS = Object.keys(
  savedStorage({} as Site),
) as (keyof SiteStorageFields)[];
export const STORAGE_DRAFT_KEYS = siteDraftKeys('storage', STORAGE_FIELDS);

export function SiteStorageSection({ site }: { site: Site }) {
  const { t } = useTranslation('sites');
  const updateSite = useUpdateSite();
  const form = useSiteDraft('storage', savedStorage(site));

  const save = () =>
    updateSite.mutate(
      { siteId: site.id, input: storageUpdatePayload(form.values) },
      {
        onSuccess: () => {
          form.reset();
          toast.success(t('storage.saved'));
        },
        onError: (error: Error) => toast.error(errorMessage(error)),
      },
    );

  return (
    <SettingsCard
      title={t('storage.title')}
      description={t('storage.description')}
      contentClassName="space-y-4 divide-y-0 p-5 sm:p-6"
      footer={
        <SettingsSaveFooter
          dirty={form.dirty}
          saving={updateSite.isPending}
          onSave={save}
          onReset={form.reset}
          note="Leave access keys blank to keep the stored ones."
        />
      }
    >
      <StorageProviderFields
        value={form.values}
        onChange={form.patch}
        editing
      />
    </SettingsCard>
  );
}
