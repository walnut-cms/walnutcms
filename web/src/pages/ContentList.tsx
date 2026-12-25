import {
  Archive,
  ArrowCounterClockwise,
  DotsThree,
  FileText,
  PencilLine,
  Plus,
  MagnifyingGlass as Search,
} from '@phosphor-icons/react';
import { useCallback, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';
import { toast } from 'sonner';
import {
  AuthorFilter,
  SortHead,
  useContentListView,
  ViewMenu,
} from '@/components/content/ContentListView';
import {
  EntrySelectionBar,
  useEntrySelection,
} from '@/components/content/EntrySelection';
import { SingleEntry } from '@/components/content/SingleEntry';
import { LocaleChips } from '@/components/localization/LocaleChips';
import {
  ALL_LOCALES,
  LocaleSelect,
} from '@/components/localization/LocaleSelect';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { ContentStageBadge } from '@/components/ui/content-stage-badge';
import { DataTableFrame } from '@/components/ui/data-table-frame';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import {
  EmptyState,
  EmptyStateDescription,
  EmptyStateIcon,
  EmptyStateTitle,
} from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import {
  Page,
  PageActions,
  PageHeader,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Skeleton } from '@/components/ui/skeleton';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { TablePager } from '@/components/ui/table-pager';
import { Tabs, TabsCount, TabsList, TabsTrigger } from '@/components/ui/tabs';
import { useAuth } from '@/contexts/AuthContext';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import {
  useArchiveContentEntry,
  useArchivedContent,
  useContentEntries,
  useContentStats,
  useContentType,
  useRestoreArchivedContentEntry,
} from '@/hooks/useContent';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';
import { useSiteLocales } from '@/hooks/useLocalization';
import { usePageBounds } from '@/hooks/usePageBounds';
import { useSelectedSite } from '@/hooks/useSites';
import { useUsageConfirm } from '@/hooks/useUsage';
import { hasPermission } from '@/lib/api';
import type { ContentListFilter } from '@/lib/contentList';
import {
  archivedStagePresentation,
  contentStagePresentation,
} from '@/lib/contentStatus';
import { formatDateTime, formatRelativeTime } from '@/lib/format';
import { errorMessage } from '@/lib/utils';

const PAGE_SIZE = 20;
const ARCHIVED = 'archived';

const STATUS_TABS = [
  'all',
  'published',
  'draft',
  'in_review',
  'scheduled',
  ARCHIVED,
] as const;

export function ContentList() {
  const { typeKey = '' } = useParams();
  const { siteId, site } = useSelectedSite();
  const { user } = useAuth();
  const [searchParams] = useSearchParams();
  const { data: contentType } = useContentType(siteId, typeKey);
  const preferenceKey = `cms_list:${user?.id}:${siteId}:${typeKey}`;
  if (contentType?.is_single && searchParams.get('stage') !== ARCHIVED) {
    return (
      <SingleEntry
        key={preferenceKey}
        siteId={siteId}
        contentType={contentType}
      />
    );
  }
  return (
    <ContentListForType
      key={preferenceKey}
      preferenceKey={preferenceKey}
      canArchive={hasPermission(site, 'content:archive')}
      typeKey={typeKey}
      siteId={siteId}
    />
  );
}

function ContentListForType({
  preferenceKey,
  canArchive,
  typeKey,
  siteId,
}: {
  preferenceKey: string;
  canArchive: boolean;
  typeKey: string;
  siteId: string;
}) {
  const { t } = useTranslation(['content', 'common']);
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  // The page belongs to the filters it was picked under. Any change to them,
  // typed here or arriving by navigation (quick search, dashboard links),
  // starts again from the first page instead of skipping the first matches.
  const filterKey = searchParams.toString();
  const [pageState, setPageState] = useState({ filterKey, page: 1 });
  const page = pageState.filterKey === filterKey ? pageState.page : 1;
  const setPage = useCallback(
    (next: number) => setPageState({ filterKey, page: next }),
    [filterKey],
  );
  const search = searchParams.get('q') ?? '';
  const stage = searchParams.get('stage') || 'all';
  const isArchivedView = stage === ARCHIVED;
  const deferredSearch = useDebouncedValue(search);

  const author = searchParams.get('author') ?? '';
  const sort = searchParams.get('sort') || '-updated';
  const setFilter = (key: ContentListFilter, value: string) => {
    setSearchParams(
      (current) => {
        const next = new URLSearchParams(current);
        if (value) next.set(key, value);
        else next.delete(key);
        return next;
      },
      { replace: true },
    );
  };
  const view = useContentListView(preferenceKey, sort, (next) =>
    setFilter('sort', next === '-updated' ? '' : next),
  );
  const {
    slug: [showSlug],
    author: [showAuthor],
    updated: [showUpdated],
    status: [showStatus],
    languages: [showLanguages],
  } = view.columns;
  const changeStage = (value: string) =>
    setFilter('stage', value === 'all' ? '' : value);

  const { data: contentType, isLoading: contentTypeLoading } = useContentType(
    siteId,
    typeKey,
  );
  const { data: locales = [] } = useSiteLocales(siteId);
  // Languages matter only on a translatable type of a site with several.
  const localized = Boolean(contentType?.is_localized) && locales.length > 1;
  const defaultLocale = locales.find((locale) => locale.is_default)?.code ?? '';
  const requestedLocale = searchParams.get('locale') ?? '';
  const locale =
    requestedLocale === ALL_LOCALES ||
    locales.some((candidate) => candidate.code === requestedLocale)
      ? requestedLocale
      : defaultLocale;
  const listLocale = localized ? locale || undefined : undefined;
  const changeLocale = (value: string) =>
    setFilter('locale', value === defaultLocale ? '' : value);

  const filters = {
    typeKey,
    search: deferredSearch.trim() || undefined,
    author: author || undefined,
    sort: sort === '-updated' ? undefined : sort,
    limit: PAGE_SIZE,
    offset: (page - 1) * PAGE_SIZE,
  };
  const entries = useContentEntries(
    {
      ...filters,
      siteId,
      locale: listLocale,
      stage: stage === 'all' ? undefined : stage,
    },
    { enabled: !isArchivedView },
  );
  const archive = useArchivedContent(siteId, {
    ...filters,
    enabled: isArchivedView,
  });
  const { data: counts } = useContentStats(siteId, typeKey, listLocale);
  const tabCounts: Record<string, number> | undefined = counts
    ? { ...counts.stages, all: counts.all, archived: counts.archived }
    : undefined;

  const archiveContentEntry = useArchiveContentEntry();
  const restoreContentEntry = useRestoreArchivedContentEntry();
  const { confirmDelete, dialog: confirmDialog } = useConfirmDelete();
  const { confirmArchive } = useUsageConfirm('content', confirmDelete);

  const handleArchive = async (entryId: string, title: string) => {
    const confirmed = await confirmArchive([entryId], {
      title: t('actions.archiveTitle', { title }),
    });
    if (!confirmed) return;
    try {
      await archiveContentEntry.mutateAsync({ siteId, typeKey, entryId });
      toast.success(t('actions.archived'), {
        action: {
          label: t('list.undo'),
          onClick: () => void handleRestore(entryId),
        },
      });
    } catch (error) {
      toast.error(errorMessage(error, t('actions.archiveFailed')));
    }
  };

  const handleRestore = async (entryId: string) => {
    try {
      await restoreContentEntry.mutateAsync({ siteId, typeKey, entryId });
      toast.success(t('archive.restored'));
    } catch (error) {
      toast.error(errorMessage(error, t('archive.restoreFailed')));
    }
  };

  const query = isArchivedView ? archive : entries;
  const { isError } = query;
  // Skeletons are for the first load only. Changing page, tab or search keeps
  // the previous rows on screen until the next ones arrive.
  const isLoading = query.isPending;
  const items = query.data?.items ?? [];
  const total = query.data?.total ?? 0;
  const selection = useEntrySelection(items, page + ':' + filterKey);
  const selectedCount = selection.ids.length;
  const busy =
    query.isPlaceholderData ||
    search !== deferredSearch ||
    selection.bulk.isPending ||
    archiveContentEntry.isPending ||
    restoreContentEntry.isPending;

  usePageBounds(
    page,
    PAGE_SIZE,
    isLoading || isError || query.isPlaceholderData ? undefined : total,
    setPage,
  );
  const term = deferredSearch.trim();

  const emptyCollection =
    !localized &&
    stage === 'all' &&
    counts?.all === 0 &&
    counts.archived === 0 &&
    !author &&
    !search &&
    !term &&
    !isError &&
    !isLoading &&
    !items.length;
  const stages = [
    ...new Set([...STATUS_TABS, ...Object.keys(counts?.stages ?? {}), stage]),
  ];
  const stageName = (key: string) =>
    STATUS_TABS.some((tab) => tab === key)
      ? t(`list.tabs.${key}` as 'list.tabs.all')
      : contentStagePresentation(key).label;
  const newButton = (
    <Button
      onClick={() =>
        navigate(
          localized && locale && locale !== ALL_LOCALES
            ? `/content/${typeKey}/new?locale=${encodeURIComponent(locale)}`
            : `/content/${typeKey}/new`,
        )
      }
    >
      <Plus className="h-4 w-4" />
      {t('list.new')}
    </Button>
  );
  return (
    <Page className="@container space-y-4 lg:space-y-5">
      <PageHeader className="flex-row items-center justify-between sm:items-center">
        <PageHeading>
          <PageTitle className="truncate">
            {contentTypeLoading
              ? t('common:loading')
              : contentType?.name || t('list.content')}
          </PageTitle>
        </PageHeading>
        {!emptyCollection && !contentType?.is_single && (
          <PageActions>{newButton}</PageActions>
        )}
      </PageHeader>
      {!emptyCollection && (
        <div className="flex flex-wrap items-center gap-2">
          <Tabs
            className="hidden @[56rem]:block"
            value={stage}
            onValueChange={changeStage}
          >
            <TabsList aria-label={t('list.statusTabs')}>
              {stages.map((tab) => (
                <TabsTrigger key={tab} value={tab}>
                  {stageName(tab)}
                  {tabCounts && <TabsCount>{tabCounts[tab] ?? 0}</TabsCount>}
                </TabsTrigger>
              ))}
            </TabsList>
          </Tabs>
          <Select value={stage} onValueChange={changeStage}>
            <SelectTrigger
              className="w-auto max-w-[48%] @[56rem]:hidden"
              aria-label={t('list.statusTabs')}
            >
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {stages.map((tab) => (
                <SelectItem key={tab} value={tab}>
                  {stageName(tab)}{' '}
                  {tabCounts && (
                    <span className="text-muted-foreground">
                      {tabCounts[tab] ?? 0}
                    </span>
                  )}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          {localized && !isArchivedView && (
            <LocaleSelect
              value={locale || defaultLocale}
              locales={locales}
              onChange={changeLocale}
              includeAll
              label={t('locales.filter')}
            />
          )}
          <div className="relative ml-auto min-w-32 flex-1 @max-[25rem]:order-last @max-[25rem]:basis-full @[30rem]:min-w-40 @[30rem]:max-w-xs">
            <Search className="absolute left-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" />
            <Input
              aria-label={t('list.filter')}
              value={search}
              onChange={(event) => {
                setFilter('q', event.target.value);
              }}
              type="search"
              placeholder={t('list.filterPlaceholder')}
              className="pl-9"
            />
          </div>
          <AuthorFilter
            authors={counts?.authors}
            value={author}
            onChange={(value) => setFilter('author', value)}
          />
          <ViewMenu view={view} localized={localized} />
        </div>
      )}

      {canArchive &&
        selectedCount > 0 &&
        !isError &&
        !query.isPlaceholderData && (
          <EntrySelectionBar
            siteId={siteId}
            typeKey={typeKey}
            archived={isArchivedView}
            selection={selection}
          />
        )}
      {isError ? (
        <EmptyState role="alert">
          <EmptyStateTitle>{t('list.loadError')}</EmptyStateTitle>
          <Button
            variant="outline"
            className="mt-4"
            onClick={() => void query.refetch()}
          >
            {t('common:actions.retry')}
          </Button>
        </EmptyState>
      ) : isLoading ? (
        <div className="space-y-2">
          {Array.from({ length: 6 }).map((_, index) => (
            <Skeleton key={index} className="h-12 w-full rounded-lg" />
          ))}
        </div>
      ) : items.length > 0 ? (
        <DataTableFrame>
          {/* min-w-0: the default min-w-max would let the full-width title
              column stretch the table without limit. */}
          <Table className="min-w-0">
            <TableHeader>
              <TableRow>
                {canArchive && (
                  <TableHead className="w-1">
                    <Checkbox
                      aria-label={t('list.selectPage')}
                      disabled={busy}
                      checked={
                        selectedCount === items.length
                          ? true
                          : selectedCount
                            ? 'indeterminate'
                            : false
                      }
                      onCheckedChange={(checked) =>
                        selection.togglePage(checked === true)
                      }
                    />
                  </TableHead>
                )}
                <SortHead view={view} field="title" />
                {localized && showLanguages && (
                  <TableHead className="hidden @[45rem]:table-cell">
                    {t('locales.column')}
                  </TableHead>
                )}
                {showStatus && (
                  <SortHead
                    view={view}
                    field="status"
                    className="hidden @[28rem]:table-cell"
                  />
                )}
                {showAuthor && (
                  <SortHead
                    view={view}
                    field="author"
                    className="hidden @[40rem]:table-cell"
                  />
                )}
                {showUpdated && (
                  <SortHead
                    view={view}
                    field="updated"
                    className="hidden @[36rem]:table-cell"
                  />
                )}
                <TableHead className="w-1 text-right">
                  <span className="sr-only @[28rem]:not-sr-only">
                    {t('list.columns.actions')}
                  </span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((entry) => {
                const meta = isArchivedView
                  ? archivedStagePresentation()
                  : contentStagePresentation(entry.current_stage_key);
                // "Live" only adds something when the stage does not already
                // say so: a published entry that is being revised.
                const hasLiveVersion =
                  !isArchivedView &&
                  Boolean(entry.published_version_id) &&
                  entry.current_stage_key !== 'published';
                const status = (
                  <div className="flex items-center gap-2">
                    <ContentStageBadge stage={meta} />
                    {hasLiveVersion && <Badge>{t('list.live')}</Badge>}
                  </div>
                );
                const title = entry.display_title || t('common:untitled');
                const selected = selection.ids.includes(entry.id);
                const updated = (
                  <time
                    dateTime={entry.updated_at}
                    title={formatDateTime(entry.updated_at)}
                  >
                    {formatRelativeTime(entry.updated_at)}
                  </time>
                );
                const languages = localized && showLanguages && (
                  <LocaleChips
                    locales={locales}
                    translations={entry.translations ?? []}
                    currentEntryId={entry.id}
                    entryPath={(id) => `/content/${typeKey}/${id}`}
                  />
                );
                return (
                  <TableRow
                    data-state={selected ? 'selected' : undefined}
                    key={entry.id}
                    className="cursor-pointer"
                    onClick={() => navigate(`/content/${typeKey}/${entry.id}`)}
                  >
                    {canArchive && (
                      <TableCell onClick={(event) => event.stopPropagation()}>
                        <Checkbox
                          checked={selected}
                          disabled={busy}
                          aria-label={t('list.selectEntry', { title })}
                          onCheckedChange={(checked) =>
                            selection.toggle(entry.id, checked === true)
                          }
                        />
                      </TableCell>
                    )}
                    {/* The title column takes the width the others leave and
                        truncates, so a long title never pushes them away. */}
                    <TableCell className="w-full min-w-28 max-w-0">
                      <Link
                        to={`/content/${typeKey}/${entry.id}`}
                        className="line-clamp-2 font-medium whitespace-normal wrap-anywhere hover:underline"
                        title={entry.display_title || undefined}
                        onClick={(e) => e.stopPropagation()}
                      >
                        {title}
                      </Link>
                      {showSlug && entry.slug && (
                        <div
                          title={entry.slug}
                          className="mt-0.5 truncate text-xs text-muted-foreground"
                        >
                          {entry.slug}
                        </div>
                      )}
                      {showStatus && (
                        <div className="mt-1 @[28rem]:hidden">{status}</div>
                      )}
                      {languages && (
                        <div className="mt-1 @[45rem]:hidden">{languages}</div>
                      )}
                      {(showAuthor || showUpdated) && (
                        <div className="flex flex-wrap gap-x-2 text-xs text-muted-foreground @[40rem]:hidden">
                          {showAuthor && (
                            <span className="truncate">
                              {entry.author_name || '—'}
                            </span>
                          )}
                          {showUpdated && (
                            <span className="@[36rem]:hidden">{updated}</span>
                          )}
                        </div>
                      )}
                    </TableCell>
                    {languages && (
                      <TableCell className="hidden @[45rem]:table-cell">
                        {languages}
                      </TableCell>
                    )}
                    {showStatus && (
                      <TableCell className="hidden @[28rem]:table-cell">
                        {status}
                      </TableCell>
                    )}
                    {showAuthor && (
                      <TableCell
                        className="hidden max-w-40 truncate text-muted-foreground @[40rem]:table-cell"
                        title={entry.author_name}
                      >
                        {entry.author_name || '—'}
                      </TableCell>
                    )}
                    {showUpdated && (
                      <TableCell className="hidden text-muted-foreground @[36rem]:table-cell">
                        {updated}
                      </TableCell>
                    )}
                    <TableCell
                      className="text-right"
                      onClick={(e) => e.stopPropagation()}
                    >
                      <DropdownMenu>
                        <DropdownMenuTrigger asChild>
                          <Button
                            disabled={busy}
                            variant="ghost"
                            size="icon-sm"
                            aria-label={t('list.menu', { title })}
                          >
                            <DotsThree className="size-5" />
                          </Button>
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="end">
                          <DropdownMenuItem asChild>
                            <Link to={`/content/${typeKey}/${entry.id}`}>
                              <PencilLine />
                              {t('list.edit')}
                            </Link>
                          </DropdownMenuItem>
                          {canArchive &&
                            (isArchivedView ? (
                              <DropdownMenuItem
                                onSelect={() => void handleRestore(entry.id)}
                              >
                                <ArrowCounterClockwise />
                                {t('archive.restore')}
                              </DropdownMenuItem>
                            ) : (
                              <DropdownMenuItem
                                onSelect={() =>
                                  void handleArchive(entry.id, title)
                                }
                              >
                                <Archive />
                                {t('list.archive')}
                              </DropdownMenuItem>
                            ))}
                        </DropdownMenuContent>
                      </DropdownMenu>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>

          <TablePager
            page={page}
            pageSize={PAGE_SIZE}
            total={total}
            rows={(count) => t('list.rows', { count })}
            onPageChange={setPage}
          />
        </DataTableFrame>
      ) : (
        <EmptyState role="status">
          <EmptyStateIcon>
            {term ? <Search /> : isArchivedView ? <Archive /> : <FileText />}
          </EmptyStateIcon>
          {emptyCollection ? (
            <>
              <EmptyStateTitle>{t('list.emptyTitle')}</EmptyStateTitle>
              <EmptyStateDescription>{t('list.empty')}</EmptyStateDescription>
              <div className="mt-4">{newButton}</div>
            </>
          ) : (
            <>
              <EmptyStateTitle className="max-w-full wrap-anywhere">
                {term
                  ? t('list.noMatch', { query: term })
                  : author
                    ? t('list.noStage')
                    : isArchivedView
                      ? t('list.emptyArchived')
                      : stage === 'all'
                        ? t('list.empty')
                        : t('list.noStage')}
              </EmptyStateTitle>
              {(term || author || stage !== 'all' || page > 1) && (
                <Button
                  variant="outline"
                  className="mt-4"
                  onClick={() => {
                    if (term) setFilter('q', '');
                    else if (author) setFilter('author', '');
                    else changeStage('all');
                  }}
                >
                  {term
                    ? t('list.clear')
                    : author
                      ? t('list.clearAuthor')
                      : t('list.showAll')}
                </Button>
              )}
            </>
          )}
        </EmptyState>
      )}
      {confirmDialog}
    </Page>
  );
}
