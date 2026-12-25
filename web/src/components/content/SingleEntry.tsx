import { FileText } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Link, Navigate } from 'react-router';
import { ALL_LOCALES } from '@/components/localization/LocaleSelect';
import { Button } from '@/components/ui/button';
import {
  EmptyState,
  EmptyStateDescription,
  EmptyStateIcon,
  EmptyStateTitle,
} from '@/components/ui/empty-state';
import { Page, PageHeading, PageTitle } from '@/components/ui/page';
import { Skeleton } from '@/components/ui/skeleton';
import { useContentEntries, useContentStats } from '@/hooks/useContent';
import { useSiteLocales } from '@/hooks/useLocalization';
import type { ContentType } from '@/lib/api';
import { contentListHref } from '@/lib/contentList';

/**
 * Where a content type that holds one entry opens: the entry itself, in the
 * site's default language when it has that one, or the button to create it.
 * An archived entry still counts, so it is shown to be restored instead.
 */
export function SingleEntry({
  siteId,
  contentType,
}: {
  siteId: string;
  contentType: ContentType;
}) {
  const { t } = useTranslation(['content', 'common']);
  const typeKey = contentType.key;
  const entries = useContentEntries({
    siteId,
    typeKey,
    locale: ALL_LOCALES,
    limit: 100,
  });
  const stats = useContentStats(siteId, typeKey);
  const locales = useSiteLocales(siteId);
  const queries = [entries, stats, locales];

  // Answers cached before this page opened may name an entry that has since
  // been archived, so they wait for the refresh already on its way.
  const settled = queries.every(
    (query) => query.data && (query.isFetchedAfterMount || !query.isFetching),
  );
  if (settled) {
    const defaultLocale = locales.data?.find((locale) => locale.is_default);
    const items = entries.data?.items ?? [];
    const entry =
      items.find((item) => item.locale === defaultLocale?.code) ?? items[0];
    if (entry)
      return <Navigate to={`/content/${typeKey}/${entry.id}`} replace />;
    if (stats.data?.archived) {
      return (
        <Navigate
          to={contentListHref(typeKey, { stage: 'archived' })}
          replace
        />
      );
    }
  }

  return (
    <Page>
      <PageHeading>
        <PageTitle className="truncate">{contentType.name}</PageTitle>
      </PageHeading>
      {settled ? (
        <EmptyState role="status">
          <EmptyStateIcon>
            <FileText />
          </EmptyStateIcon>
          <EmptyStateTitle>{t('list.emptySingleTitle')}</EmptyStateTitle>
          <EmptyStateDescription>{t('list.emptySingle')}</EmptyStateDescription>
          <Button className="mt-4" asChild>
            <Link to={`/content/${typeKey}/new`}>{t('list.create')}</Link>
          </Button>
        </EmptyState>
      ) : queries.some((query) => query.isError) ? (
        <EmptyState role="alert">
          <EmptyStateTitle>{t('list.loadError')}</EmptyStateTitle>
          <Button
            variant="outline"
            className="mt-4"
            onClick={() => {
              for (const query of queries) void query.refetch();
            }}
          >
            {t('common:actions.retry')}
          </Button>
        </EmptyState>
      ) : (
        <Skeleton className="h-40 w-full rounded-lg" />
      )}
    </Page>
  );
}
