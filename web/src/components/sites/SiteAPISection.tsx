import { Trans, useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { toast } from 'sonner';
import { apiModeOptions } from '@/components/settings/APISettingsSection';
import {
  describedBy,
  SettingRow,
  SettingsCard,
  SettingsSaveFooter,
} from '@/components/settings/SettingsCard';
import { CopyField } from '@/components/ui/copy-field';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { countActiveKeys, useSiteAPIKeys } from '@/hooks/useSiteAPIKeys';
import { useUpdateSite } from '@/hooks/useSites';
import { i18n } from '@/i18n';
import type {
  APIMode,
  APIModeOverride,
  Site,
  UpdateSiteInput,
} from '@/lib/api';
import { errorMessage } from '@/lib/utils';
import { siteDraftKeys, useSiteDraft } from './siteDrafts';

const API_FIELDS = ['mode', 'access'] as const;
export const API_DRAFT_KEYS = siteDraftKeys('api', API_FIELDS);

function modeLabel(mode: APIMode) {
  return apiModeOptions.find((option) => option.value === mode)?.label ?? mode;
}

const servesREST = (mode: APIMode) => mode === 'rest' || mode === 'both';
const servesGraphQL = (mode: APIMode) => mode === 'graphql' || mode === 'both';

function EndpointsCard({ site }: { site: Site }) {
  const { t } = useTranslation('sites');
  const mode = site.effective_api_mode;
  const restURL = site.public_rest_base_url || site.public_api_base_url;

  return (
    <SettingsCard
      title={t('api.endpoints')}
      description={t('api.endpointsHint')}
    >
      <SettingRow
        label={t('api.restUrl')}
        description={servesREST(mode) ? t('api.restUrlHint') : t('api.restOff')}
        stacked
      >
        <CopyField value={restURL} label={t('api.copyRest')} />
      </SettingRow>
      <SettingRow
        label={t('api.graphqlUrl')}
        description={
          servesGraphQL(mode) ? t('api.graphqlUrlHint') : t('api.graphqlOff')
        }
        stacked
      >
        <CopyField
          value={site.public_graphql_url}
          label={t('api.copyGraphql')}
        />
      </SettingRow>
    </SettingsCard>
  );
}

function accessDescription(
  requiresKey: boolean,
  activeKeys: number | undefined,
  siteId: string,
) {
  if (!requiresKey) {
    return i18n.t('sites:api.accessOff');
  }
  if (activeKeys === undefined) {
    return i18n.t('sites:api.accessOn');
  }
  if (activeKeys === 0) {
    return (
      <Trans
        ns="sites"
        i18nKey="api.accessNoKeys"
        components={{
          anchor: (
            <Link
              to={`/sites/${siteId}/api-keys`}
              className="font-medium text-foreground underline underline-offset-4"
            />
          ),
        }}
      />
    );
  }
  return i18n.t('sites:api.accessKeys', { count: activeKeys });
}

function PublicAPICard({ site }: { site: Site }) {
  const { t } = useTranslation('sites');
  const updateSite = useUpdateSite();
  const { data: keys } = useSiteAPIKeys(site.id);
  const { confirmDelete, dialog } = useConfirmDelete();
  const form = useSiteDraft('api', {
    mode: (site.api_mode_override ?? 'inherit') as APIModeOverride,
    access: site.api_access_mode,
  });
  const requiresKey = form.values.access === 'api_key_required';

  const save = async () => {
    const input: UpdateSiteInput = {};
    if (form.dirtyFields.includes('mode')) {
      input.api_mode_override =
        form.values.mode === 'inherit' ? '' : form.values.mode;
    }
    if (form.dirtyFields.includes('access')) {
      input.api_access_mode = form.values.access;
      if (form.values.access === 'public') {
        const confirmed = await confirmDelete({
          title: t('api.makePublicTitle'),
          description: t('api.makePublicDescription'),
          confirmLabel: t('api.makePublic'),
        });
        if (!confirmed) return;
      }
    }
    updateSite.mutate(
      { siteId: site.id, input },
      {
        onSuccess: () => {
          form.reset();
          toast.success(t('api.saved'));
        },
        onError: (error: Error) => toast.error(errorMessage(error)),
      },
    );
  };

  return (
    <SettingsCard
      title={t('api.title')}
      description={t('api.description')}
      footer={
        <SettingsSaveFooter
          dirty={form.dirty}
          saving={updateSite.isPending}
          onSave={() => void save()}
          onReset={form.reset}
          note={t('api.note')}
        />
      }
    >
      <SettingRow
        controlId="site-api-mode"
        label={t('api.mode')}
        description={t('api.modeHint', {
          mode: modeLabel(site.effective_api_mode),
        })}
      >
        <Select
          value={form.values.mode}
          onValueChange={(value) => form.set('mode', value as APIModeOverride)}
        >
          <SelectTrigger
            id="site-api-mode"
            className="w-full sm:w-48"
            aria-describedby={describedBy('site-api-mode')}
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="inherit">{t('api.inherit')}</SelectItem>
            {apiModeOptions.map((option) => (
              <SelectItem key={option.value} value={option.value}>
                {option.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </SettingRow>
      <SettingRow
        controlId="site-require-key"
        label={t('api.requireKey')}
        description={accessDescription(
          requiresKey,
          keys ? countActiveKeys(keys) : undefined,
          site.id,
        )}
      >
        <Switch
          id="site-require-key"
          checked={requiresKey}
          onCheckedChange={(checked) =>
            form.set('access', checked ? 'api_key_required' : 'public')
          }
          aria-describedby={describedBy('site-require-key')}
        />
      </SettingRow>
      {dialog}
    </SettingsCard>
  );
}

export function SiteAPISection({ site }: { site: Site }) {
  return (
    <>
      <PublicAPICard site={site} />
      <EndpointsCard site={site} />
    </>
  );
}
