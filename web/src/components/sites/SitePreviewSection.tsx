import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { toast } from 'sonner';
import {
  describedBy,
  SettingRow,
  SettingsCard,
  SettingsSaveFooter,
} from '@/components/settings/SettingsCard';
import { Input } from '@/components/ui/input';
import { countActiveKeys, useSiteAPIKeys } from '@/hooks/useSiteAPIKeys';
import { useUpdateSite } from '@/hooks/useSites';
import type { Site } from '@/lib/api';
import { errorMessage } from '@/lib/utils';
import { siteDraftKeys, useSiteDraft } from './siteDrafts';

export const PREVIEW_DRAFT_KEYS = siteDraftKeys('preview', ['url']);

/**
 * Where editors' Preview button sends them: a route on the site's frontend
 * that trades the preview token, with the site's API key, for the draft.
 */
export function SitePreviewSection({ site }: { site: Site }) {
  const { t } = useTranslation('sites');
  const updateSite = useUpdateSite();
  const { data: keys } = useSiteAPIKeys(site.id);
  const form = useSiteDraft('preview', { url: site.preview_url ?? '' });
  const hasKey = keys ? countActiveKeys(keys) > 0 : true;

  const save = () =>
    updateSite.mutate(
      { siteId: site.id, input: { preview_url: form.values.url.trim() } },
      {
        onSuccess: () => {
          form.reset();
          toast.success(t('preview.saved'));
        },
        onError: (error: Error) => toast.error(errorMessage(error)),
      },
    );

  return (
    <SettingsCard
      title={t('preview.title')}
      description={t('preview.description')}
      footer={
        <SettingsSaveFooter
          dirty={form.dirty}
          saving={updateSite.isPending}
          onSave={save}
          onReset={form.reset}
          note={t('preview.note')}
        />
      }
    >
      <SettingRow
        controlId="site-preview-url"
        label={t('preview.url')}
        description={
          hasKey ? (
            t('preview.urlHint')
          ) : (
            <>
              {t('preview.needsKey')}{' '}
              <Link
                to={`/sites/${site.id}/api-keys`}
                className="font-medium text-foreground underline underline-offset-4"
              >
                {t('preview.createKey')}
              </Link>
            </>
          )
        }
        stacked
      >
        <Input
          id="site-preview-url"
          type="url"
          value={form.values.url}
          onChange={(event) => form.set('url', event.target.value)}
          placeholder="https://example.com/api/preview"
          autoComplete="off"
          spellCheck={false}
          className="font-mono text-sm"
          aria-describedby={describedBy('site-preview-url')}
        />
      </SettingRow>
    </SettingsCard>
  );
}
