import { ArrowSquareOut } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Navigate, useParams } from 'react-router';
import { SectionLayout, SectionNav } from '@/components/settings/SectionNav';
import { SettingsDraftProvider } from '@/components/settings/settingsForm';
import { SITE_SECTIONS } from '@/components/sites/siteSections';
import { Notice } from '@/components/ui/notice';
import {
  BackLink,
  Page,
  PageDescription,
  PageHeader,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import { StatusBadge } from '@/components/ui/status-badge';
import { useSite } from '@/hooks/useSites';
import { errorMessage } from '@/lib/utils';

/** One site's configuration, split into sections: /sites/:id/:section. */
export function SiteSettings() {
  const { t } = useTranslation(['sites', 'common']);
  const { id: siteId = '', section: sectionId } = useParams();
  const { data: site, isLoading, isError, error } = useSite(siteId);

  const current = sectionId
    ? SITE_SECTIONS.find((section) => section.id === sectionId)
    : SITE_SECTIONS[0];
  if (!current) {
    return <Navigate to={`/sites/${siteId}`} replace />;
  }

  if (isLoading) {
    return (
      <Page>
        <BackLink to="/sites">{t('common:nav.sites')}</BackLink>
        <p className="text-sm text-muted-foreground" role="status">
          {t('page.loading')}
        </p>
      </Page>
    );
  }

  if (isError || !site) {
    return (
      <Page>
        <BackLink to="/sites">{t('common:nav.sites')}</BackLink>
        <Notice tone="danger">
          {t('page.loadFailed')}
          {error ? ` ${errorMessage(error)}` : ''}
        </Notice>
      </Page>
    );
  }

  const SectionContent = current.component;

  return (
    // Keyed by site, so unsaved edits never carry over to another site.
    <SettingsDraftProvider key={site.id}>
      <Page>
        <BackLink to="/sites">{t('common:nav.sites')}</BackLink>

        <PageHeader>
          <PageHeading>
            <div className="flex flex-wrap items-center gap-2.5">
              <PageTitle>{site.name}</PageTitle>
              {!site.is_active && (
                <StatusBadge>{t('page.inactive')}</StatusBadge>
              )}
            </div>
            <PageDescription className="flex flex-wrap items-center gap-x-2 gap-y-1">
              <span className="font-mono text-xs">{site.id}</span>
              {site.domain && (
                <>
                  <span aria-hidden="true">·</span>
                  <a
                    href={`https://${site.domain}`}
                    target="_blank"
                    rel="noopener noreferrer"
                    className="inline-flex items-center gap-1 rounded-sm hover:text-foreground hover:underline focus-visible:outline-none focus-visible:ring-[3px] focus-visible:ring-ring/35"
                  >
                    {site.domain}
                    <ArrowSquareOut className="size-3.5" aria-hidden="true" />
                    <span className="sr-only">{t('common:opensInNewTab')}</span>
                  </a>
                </>
              )}
            </PageDescription>
          </PageHeading>
        </PageHeader>

        <SectionLayout
          nav={
            <SectionNav
              sections={SITE_SECTIONS}
              currentId={current.id}
              hrefFor={(id) => `/sites/${site.id}/${id}`}
              label={t('page.settingsLabel')}
            />
          }
          title={current.label}
          description={current.description}
        >
          <SectionContent site={site} />
        </SectionLayout>
      </Page>
    </SettingsDraftProvider>
  );
}
