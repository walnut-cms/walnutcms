import { useTranslation } from 'react-i18next';
import { Navigate, useParams } from 'react-router';
import { SectionLayout, SectionNav } from '@/components/settings/SectionNav';
import {
  SettingsDraftProvider,
  useSettingsQuery,
} from '@/components/settings/settingsForm';
import { visibleSettingsSections } from '@/components/settings/settingsSections';
import { Notice } from '@/components/ui/notice';
import { Page, PageHeader, PageHeading, PageTitle } from '@/components/ui/page';
import { useAuth } from '@/contexts/AuthContext';
import { useAvailableUpdate } from '@/hooks/useSystemUpdate';
import { errorMessage } from '@/lib/utils';

export function Settings() {
  const { t } = useTranslation(['settings', 'common']);
  const { section: sectionId } = useParams();
  const { user, isLoading } = useAuth();
  const settingsQuery = useSettingsQuery();
  const availableUpdate = useAvailableUpdate();

  // Section visibility depends on the role, so wait for it before deciding
  // that a section in the URL does not exist.
  if (isLoading || !user) {
    return (
      <Page>
        <p className="text-sm text-muted-foreground" role="status">
          {t('page.loading')}
        </p>
      </Page>
    );
  }

  const sections = visibleSettingsSections(user.role === 'super_admin');
  const current = sectionId
    ? sections.find((section) => section.id === sectionId)
    : sections[0];

  if (!current) {
    return <Navigate to="/settings" replace />;
  }

  const SectionContent = current.component;
  // Cards show stored values, so they wait for them instead of showing
  // defaults that may not be what the server applies.
  const sectionBody = settingsQuery.isLoading ? (
    <p className="text-sm text-muted-foreground" role="status">
      {t('page.loading')}
    </p>
  ) : settingsQuery.isError ? (
    <Notice tone="danger">
      {t('page.loadFailed')} {errorMessage(settingsQuery.error)}
    </Notice>
  ) : (
    <SectionContent />
  );

  return (
    <SettingsDraftProvider>
      <Page>
        <PageHeader>
          <PageHeading>
            <PageTitle>{t('page.title')}</PageTitle>
          </PageHeading>
        </PageHeader>

        <SectionLayout
          nav={
            <SectionNav
              sections={sections}
              currentId={current.id}
              hrefFor={(id) => `/settings/${id}`}
              label={t('page.title')}
              notices={
                availableUpdate
                  ? { updates: t('common:nav.updateAvailable') }
                  : undefined
              }
            />
          }
          title={current.label}
          description={current.description}
        >
          {sectionBody}
        </SectionLayout>
      </Page>
    </SettingsDraftProvider>
  );
}
