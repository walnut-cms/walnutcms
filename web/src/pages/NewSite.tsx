import { CircleNotch } from '@phosphor-icons/react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useNavigate } from 'react-router';
import { toast } from 'sonner';
import { StorageProviderFields } from '@/components/StorageProviderFields';
import { Button } from '@/components/ui/button';
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
  BackLink,
  Page,
  PageActions,
  PageDescription,
  PageHeader,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import { api, type SiteStorageFields } from '@/lib/api';
import {
  COMMON_LOCALE_CODES,
  LOCALE_CODE_PATTERN,
  languageDisplayName,
} from '@/lib/languages';
import { queryKeys } from '@/lib/queryKeys';
import { errorMessage } from '@/lib/utils';

interface CreateSiteRequest extends SiteStorageFields {
  id: string;
  name: string;
  domain?: string;
  description?: string;
  /** Code of the site's first language. */
  default_locale?: string;
  default_locale_name?: string;
}

export function NewSite() {
  const { t } = useTranslation(['sites', 'common']);
  const navigate = useNavigate();
  const queryClient = useQueryClient();
  const [formData, setFormData] = useState<Partial<CreateSiteRequest>>({
    storage_provider: 'r2',
    s3_region: 'us-east-1',
    s3_is_private: false,
    default_locale: 'en',
  });
  const defaultLocale = (formData.default_locale ?? '').trim();
  const localeError =
    defaultLocale && !LOCALE_CODE_PATTERN.test(defaultLocale)
      ? t('newSite.languageInvalid')
      : undefined;

  const createMutation = useMutation({
    mutationFn: (data: CreateSiteRequest) =>
      api.post('/admin/sites-management', data),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.sites });
      toast.success(t('newSite.created'));
      navigate('/');
    },
    onError: (error: Error) => {
      toast.error(errorMessage(error));
    },
  });

  const handleCreate = () => {
    if (!formData.id || !formData.name) {
      toast.error(t('newSite.requiredFields'));
      return;
    }
    if (localeError) {
      toast.error(localeError);
      return;
    }

    if (formData.storage_provider === 'r2') {
      if (
        !formData.r2_bucket ||
        !formData.r2_access_key ||
        !formData.r2_secret_key ||
        !formData.r2_endpoint ||
        !formData.r2_public_url
      ) {
        toast.error(t('newSite.r2Required'));
        return;
      }
    } else if (formData.storage_provider === 's3') {
      if (
        !formData.s3_bucket ||
        !formData.s3_access_key ||
        !formData.s3_secret_key
      ) {
        toast.error(t('newSite.s3Required'));
        return;
      }
    }

    createMutation.mutate({
      ...formData,
      default_locale: defaultLocale || undefined,
      default_locale_name: defaultLocale
        ? languageDisplayName(defaultLocale)
        : undefined,
    } as CreateSiteRequest);
  };

  return (
    <Page className="mx-auto max-w-3xl">
      <BackLink to="/sites">{t('common:nav.sites')}</BackLink>

      <PageHeader>
        <PageHeading>
          <PageTitle>{t('list.new')}</PageTitle>
          <PageDescription>{t('newSite.description')}</PageDescription>
        </PageHeading>
        <PageActions>
          <Button variant="outline" onClick={() => navigate('/sites')}>
            {t('common:actions.cancel')}
          </Button>
          <Button onClick={handleCreate} disabled={createMutation.isPending}>
            {createMutation.isPending && (
              <CircleNotch className="h-4 w-4 animate-spin" />
            )}
            {t('newSite.create')}
          </Button>
        </PageActions>
      </PageHeader>

      <Card>
        <CardHeader>
          <CardTitle>{t('newSite.info')}</CardTitle>
          <CardDescription>{t('newSite.infoHint')}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <div className="grid grid-cols-2 gap-4">
            <div className="space-y-2">
              <Label htmlFor="id">{t('newSite.siteId')}</Label>
              <Input
                id="id"
                value={formData.id || ''}
                onChange={(e) =>
                  setFormData({
                    ...formData,
                    id: e.target.value.toLowerCase().replace(/[^a-z0-9-]/g, ''),
                  })
                }
                placeholder="my-site"
              />
              <p className="text-xs text-muted-foreground">
                {t('newSite.siteIdHint')}
              </p>
            </div>
            <div className="space-y-2">
              <Label htmlFor="name">{t('newSite.name')}</Label>
              <Input
                id="name"
                value={formData.name || ''}
                onChange={(e) =>
                  setFormData({ ...formData, name: e.target.value })
                }
                placeholder={t('newSite.namePlaceholder')}
              />
            </div>
          </div>
          <div className="grid grid-cols-2 gap-4">
            <div className="space-y-2">
              <Label htmlFor="domain">{t('general.domain')}</Label>
              <Input
                id="domain"
                value={formData.domain || ''}
                onChange={(e) =>
                  setFormData({ ...formData, domain: e.target.value })
                }
                placeholder="example.com"
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="default-locale">{t('newSite.language')}</Label>
              <Input
                id="default-locale"
                value={formData.default_locale ?? ''}
                list="default-locale-suggestions"
                className="font-mono"
                autoComplete="off"
                spellCheck={false}
                onChange={(e) =>
                  setFormData({ ...formData, default_locale: e.target.value })
                }
                aria-invalid={localeError ? true : undefined}
                aria-describedby="default-locale-hint"
              />
              <datalist id="default-locale-suggestions">
                {COMMON_LOCALE_CODES.map((code) => (
                  <option key={code} value={code}>
                    {languageDisplayName(code)}
                  </option>
                ))}
              </datalist>
              <p
                id="default-locale-hint"
                className={
                  localeError
                    ? 'text-xs text-destructive'
                    : 'text-xs text-muted-foreground'
                }
              >
                {localeError ??
                  t('newSite.languageHint', {
                    name:
                      languageDisplayName(defaultLocale) ??
                      t('newSite.languageUnknown'),
                  })}
              </p>
            </div>
          </div>
          <div className="space-y-2">
            <Label htmlFor="description">{t('general.descriptionLabel')}</Label>
            <Input
              id="description"
              value={formData.description || ''}
              onChange={(e) =>
                setFormData({ ...formData, description: e.target.value })
              }
              placeholder={t('newSite.descriptionPlaceholder')}
            />
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>{t('newSite.storage')}</CardTitle>
          <CardDescription>{t('newSite.storageHint')}</CardDescription>
        </CardHeader>
        <CardContent className="space-y-4">
          <StorageProviderFields
            value={formData}
            onChange={(patch) =>
              setFormData((current) => ({ ...current, ...patch }))
            }
          />
        </CardContent>
      </Card>
    </Page>
  );
}
