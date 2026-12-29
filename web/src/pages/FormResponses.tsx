import {
  Checks,
  DotsThree,
  DownloadSimple,
  EnvelopeSimple,
  EnvelopeSimpleOpen,
  MagnifyingGlass,
  PencilSimple,
  Trash,
  Tray,
} from '@phosphor-icons/react';
import {
  type MouseEvent,
  startTransition,
  useEffect,
  useOptimistic,
  useState,
} from 'react';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';
import { toast } from 'sonner';
import { ExportResponsesDialog } from '@/components/forms/ExportResponsesDialog';
import { FormActionsMenu } from '@/components/forms/FormActionsMenu';
import { FormResponseDialog } from '@/components/forms/FormResponseDialog';
import {
  ResponseFilterChips,
  ResponseFilterMenu,
} from '@/components/forms/ResponseFilters';
import { ResponseValue } from '@/components/forms/ResponseValue';
import {
  ALL_LOCALES,
  LocaleSelect,
} from '@/components/localization/LocaleSelect';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { DataTableFrame } from '@/components/ui/data-table-frame';
import {
  EmptyState,
  EmptyStateDescription,
  EmptyStateIcon,
  EmptyStateTitle,
} from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import {
  BackLink,
  Page,
  PageActions,
  PageDescription,
  PageHeader,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import { RowAction, RowActions } from '@/components/ui/row-action';
import { Skeleton } from '@/components/ui/skeleton';
import { StatusBadge } from '@/components/ui/status-badge';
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
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';
import { useFormActions } from '@/hooks/useFormActions';
import {
  useBulkDeleteFormResponses,
  useDeleteFormResponse,
  useForm,
  useFormResponse,
  useFormResponses,
  useRefreshFormResponses,
  useSetFormResponsesRead,
} from '@/hooks/useForms';
import { useSiteLocales } from '@/hooks/useLocalization';
import { usePageBounds } from '@/hooks/usePageBounds';
import { useSetSiteStore, useSiteStore, useSites } from '@/hooks/useSites';
import {
  type FormResponseFilters,
  type FormResponseReadFilter,
  hasPermission,
} from '@/lib/api';
import {
  hasAnswerFilters,
  readAnswerFilters,
  withAnswerFilter,
} from '@/lib/formAnswerFilters';
import { formatCount, formatDateTime } from '@/lib/format';
import { cn, errorMessage } from '@/lib/utils';

const RESPONSES_PER_PAGE = 20;
/**
 * The table shows the first few answers so it fits the page without sideways
 * scrolling; the response dialog shows every answer.
 */
const PREVIEW_FIELD_COUNT = 3;

const showError = (error: Error) => toast.error(errorMessage(error));

const stopRowClick = (event: MouseEvent) => event.stopPropagation();

/**
 * Notification emails link here with the form's site and the response, since
 * the reader may have another site selected. Calls `onOpen` with the response
 * once the site is known to be theirs, and returns the site to show.
 */
function useLinkedResponse(onOpen: (responseId: string) => void) {
  const [searchParams, setSearchParams] = useSearchParams();
  const selectedSiteId = useSiteStore();
  const setSelectedSiteId = useSetSiteStore();
  const { data: sites } = useSites();
  const linkedSiteId = searchParams.get('site');
  const linkedResponseId = searchParams.get('response');
  const siteAllowed = sites?.some((site) => site.id === linkedSiteId);

  useEffect(() => {
    if (!sites || !linkedSiteId) return;
    if (siteAllowed) {
      setSelectedSiteId(linkedSiteId);
      if (linkedResponseId) onOpen(linkedResponseId);
    }
    setSearchParams(
      (current) => {
        const next = new URLSearchParams(current);
        next.delete('site');
        next.delete('response');
        return next;
      },
      { replace: true },
    );
  }, [
    sites,
    siteAllowed,
    linkedSiteId,
    linkedResponseId,
    onOpen,
    setSelectedSiteId,
    setSearchParams,
  ]);

  return linkedSiteId && siteAllowed !== false ? linkedSiteId : selectedSiteId;
}

export function FormResponses() {
  const { formId = '' } = useParams<{ formId: string }>();
  const navigate = useNavigate();
  const [openResponseId, setOpenResponseId] = useState<string | null>(null);
  const siteId = useLinkedResponse(setOpenResponseId);

  const [search, setSearch] = useState('');
  const [filter, setFilter] = useState<FormResponseReadFilter>('all');
  const { t } = useTranslation(['forms', 'common']);
  const { data: locales = [] } = useSiteLocales(siteId);
  const severalLocales = locales.length > 1;
  const [locale, setLocale] = useState<string>(ALL_LOCALES);
  const debouncedSearch = useDebouncedValue(search);
  const [page, setPage] = useState(1);
  const [exporting, setExporting] = useState(false);
  const [searchParams, setSearchParams] = useSearchParams();
  // The router applies a new URL a moment later. Quick clicks would otherwise
  // start from the filters before the last one and lose it.
  const [pageParams, setPageParams] = useOptimistic(searchParams);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(new Set());

  const {
    data: form,
    isLoading: formLoading,
    isError: formError,
  } = useForm(siteId, formId);
  const fields = form?.schema?.fields ?? [];
  // Answer filters live in the URL, so a filtered list can be bookmarked.
  const answers = readAnswerFilters(pageParams, fields);
  const answersFiltered = Object.keys(answers).length > 0;
  const filters: FormResponseFilters = {
    search: debouncedSearch,
    filter,
    locale: locale === ALL_LOCALES ? undefined : locale,
    answers,
  };
  const {
    data: responses,
    isLoading: responsesLoading,
    isPlaceholderData: responsesPlaceholder,
  } = useFormResponses(
    siteId,
    formId,
    {
      ...filters,
      limit: RESPONSES_PER_PAGE,
      offset: (page - 1) * RESPONSES_PER_PAGE,
    },
    // The form's fields decide which filters in the URL apply.
    Boolean(form) || !hasAnswerFilters(pageParams),
  );

  const formActions = useFormActions(siteId);
  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();
  const deleteResponse = useDeleteFormResponse(siteId, formId);
  const bulkDeleteResponses = useBulkDeleteFormResponses(siteId, formId);
  const setResponsesRead = useSetFormResponsesRead(siteId, formId);
  const refreshResponses = useRefreshFormResponses();

  const { data: sites } = useSites();
  const canExport = hasPermission(
    sites?.find((site) => site.id === siteId),
    'forms:manage',
  );
  const previewFields = fields.slice(0, PREVIEW_FIELD_COUNT);
  const items = responses?.items ?? [];
  const total = responses?.total ?? 0;

  const openIndex = items.findIndex((item) => item.id === openResponseId);
  const { data: linkedResponse, isError: linkedResponseMissing } =
    useFormResponse(
      siteId,
      formId,
      responsesLoading || openIndex >= 0 ? null : openResponseId,
    );
  const openResponse = openIndex >= 0 ? items[openIndex] : linkedResponse;

  const allSelected = items.length > 0 && selectedIds.size === items.length;
  const selectedItems = items.filter((item) => selectedIds.has(item.id));
  const selectionHasUnread = selectedItems.some((item) => !item.read_at);
  const selectionHasRead = selectedItems.some((item) => item.read_at);
  const unreadCount = form?.unread_count ?? 0;

  // Opening a response marks it read for the whole team, like an inbox. The
  // lists are not refetched, so in the unread view the response stays on
  // screen while it is open, and the list catches up when the dialog closes.
  const openResponseUnread = openResponse ? !openResponse.read_at : false;
  const { mutate: setRead } = setResponsesRead;
  useEffect(() => {
    if (openResponseId && openResponseUnread) {
      setRead({ ids: [openResponseId], read: true }, { onError: showError });
    }
  }, [openResponseId, openResponseUnread, setRead]);

  useEffect(() => {
    if (!linkedResponseMissing) return;
    toast.error(t('responses.notFound'));
    setOpenResponseId(null);
  }, [linkedResponseMissing, t]);

  const closeResponse = () => {
    setOpenResponseId(null);
    if (filter === 'unread') void refreshResponses();
  };

  usePageBounds(
    page,
    RESPONSES_PER_PAGE,
    responsesPlaceholder ? undefined : responses?.total,
    setPage,
  );

  const goToPage = (nextPage: number) => {
    setPage(nextPage);
    setSelectedIds(new Set());
  };

  const changeAnswerFilter = (key: string, values: string[]) => {
    startTransition(() => {
      const next = withAnswerFilter(pageParams, key, values);
      setPageParams(next);
      setSearchParams(next, { replace: true });
    });
    goToPage(1);
  };

  const toggleSelected = (id: string) => {
    const next = new Set(selectedIds);
    if (next.has(id)) {
      next.delete(id);
    } else {
      next.add(id);
    }
    setSelectedIds(next);
  };

  const markSelected = (read: boolean) => {
    const ids = selectedItems
      .filter((item) => Boolean(item.read_at) !== read)
      .map((item) => item.id);
    setResponsesRead.mutate(
      { ids, read, refreshLists: true },
      {
        onSuccess: () => {
          setSelectedIds(new Set());
          toast.success(
            read
              ? t('responses.markedRead', { count: ids.length })
              : t('responses.markedUnread', { count: ids.length }),
          );
        },
        onError: showError,
      },
    );
  };

  const markAllRead = () => {
    setResponsesRead.mutate(
      { all: true, read: true, refreshLists: true },
      {
        onSuccess: (result) =>
          toast.success(t('responses.markedRead', { count: result.updated })),
        onError: showError,
      },
    );
  };

  const handleDeleteResponse = async (responseId: string) => {
    if (!(await confirmDelete({ title: t('responses.deleteOneTitle') })))
      return;
    deleteResponse.mutate(responseId, {
      onSuccess: () => {
        setSelectedIds((current) => {
          const next = new Set(current);
          next.delete(responseId);
          return next;
        });
        setOpenResponseId((current) =>
          current === responseId ? null : current,
        );
        toast.success(t('responses.deletedOne'));
      },
      onError: showError,
    });
  };

  const handleBulkDelete = async () => {
    const count = selectedIds.size;
    const confirmed = await confirmDelete({
      title: t('responses.deleteManyTitle', { count }),
    });
    if (!confirmed) return;
    bulkDeleteResponses.mutate(Array.from(selectedIds), {
      onSuccess: (result) => {
        setSelectedIds(new Set());
        toast.success(t('responses.deletedMany', { count: result.deleted }));
      },
      onError: showError,
    });
  };

  if (!siteId) {
    return (
      <div className="py-12 text-center text-muted-foreground">
        {t('list.selectSite')}
      </div>
    );
  }

  if (formError || (!formLoading && !form)) {
    return (
      <Page>
        <BackLink to="/forms">{t('list.title')}</BackLink>
        <EmptyState>
          <EmptyStateTitle>{t('responses.formNotFound')}</EmptyStateTitle>
          <EmptyStateDescription>
            {t('responses.formNotFoundHint')}
          </EmptyStateDescription>
        </EmptyState>
      </Page>
    );
  }

  return (
    <Page>
      <BackLink to="/forms">{t('list.title')}</BackLink>
      <PageHeader>
        <PageHeading>
          {form ? (
            <>
              <div className="flex min-w-0 items-center gap-3">
                <PageTitle className="truncate">{form.name}</PageTitle>
                <StatusBadge tone={form.is_active ? 'success' : 'neutral'}>
                  {form.is_active ? t('list.active') : t('list.inactive')}
                </StatusBadge>
              </div>
              <PageDescription>
                {form.description || t('responses.pageDescription')}
              </PageDescription>
            </>
          ) : (
            <>
              <Skeleton className="h-8 w-56" />
              <Skeleton className="h-4 w-72" />
            </>
          )}
        </PageHeading>
        {form && (
          <PageActions>
            {canExport && (
              <Button
                variant="outline"
                onClick={() => setExporting(true)}
                disabled={total === 0}
              >
                <DownloadSimple className="h-4 w-4" />
                {t('responses.export.button')}
              </Button>
            )}
            <Button variant="outline" asChild>
              <Link to={`/forms/${form.id}/edit`}>
                <PencilSimple className="h-4 w-4" />
                {t('responses.editForm')}
              </Link>
            </Button>
            <FormActionsMenu
              form={form}
              actions={formActions}
              showEdit={false}
              onDeleted={() => navigate('/forms')}
            >
              <Button
                variant="outline"
                size="icon"
                aria-label={t('responses.moreActions')}
              >
                <DotsThree className="h-4 w-4" />
              </Button>
            </FormActionsMenu>
          </PageActions>
        )}
      </PageHeader>

      <div className="flex flex-wrap items-center gap-3">
        <Tabs
          value={filter}
          onValueChange={(value) => {
            setFilter(value as FormResponseReadFilter);
            goToPage(1);
          }}
        >
          <TabsList aria-label={t('responses.statusTabs')}>
            <TabsTrigger value="all">
              {t('responses.tabs.all')}
              {form && (
                <TabsCount>{formatCount(form.response_count ?? 0)}</TabsCount>
              )}
            </TabsTrigger>
            <TabsTrigger value="unread">
              {t('responses.tabs.unread')}
              {form && <TabsCount>{formatCount(unreadCount)}</TabsCount>}
            </TabsTrigger>
          </TabsList>
        </Tabs>
        {severalLocales && (
          <LocaleSelect
            value={locale}
            locales={locales}
            includeAll
            label={t('responses.filterLanguage')}
            onChange={(value) => {
              setLocale(value);
              goToPage(1);
            }}
          />
        )}
        <div className="relative min-w-48 max-w-xs flex-1">
          <MagnifyingGlass className="absolute left-3 top-1/2 h-4 w-4 -translate-y-1/2 text-muted-foreground" />
          <Input
            placeholder={t('responses.searchPlaceholder')}
            aria-label={t('responses.search')}
            value={search}
            onChange={(event) => {
              setSearch(event.target.value);
              goToPage(1);
            }}
            className="h-9 pl-9"
          />
        </div>
        <ResponseFilterMenu
          fields={fields}
          answers={answers}
          onChange={changeAnswerFilter}
        />
        {selectedIds.size > 0 ? (
          <div className="ml-auto flex flex-wrap items-center gap-2">
            <span className="text-sm text-muted-foreground tabular-nums">
              {t('responses.selected', { count: selectedIds.size })}
            </span>
            <Button
              variant="ghost"
              size="sm"
              onClick={() => setSelectedIds(new Set())}
            >
              {t('responses.clear')}
            </Button>
            {selectionHasUnread && (
              <Button
                variant="outline"
                size="sm"
                onClick={() => markSelected(true)}
                disabled={setResponsesRead.isPending}
              >
                <EnvelopeSimpleOpen className="h-4 w-4" />
                {t('responses.markRead')}
              </Button>
            )}
            {selectionHasRead && (
              <Button
                variant="outline"
                size="sm"
                onClick={() => markSelected(false)}
                disabled={setResponsesRead.isPending}
              >
                <EnvelopeSimple className="h-4 w-4" />
                {t('responses.markUnread')}
              </Button>
            )}
            <Button
              variant="destructive"
              size="sm"
              onClick={() => void handleBulkDelete()}
              disabled={bulkDeleteResponses.isPending}
            >
              <Trash className="h-4 w-4" />
              {t('responses.deleteCount', { count: selectedIds.size })}
            </Button>
          </div>
        ) : (
          unreadCount > 0 && (
            <Button
              variant="outline"
              size="sm"
              className="ml-auto"
              onClick={markAllRead}
              disabled={setResponsesRead.isPending}
            >
              <Checks className="h-4 w-4" />
              {t('responses.markAllRead')}
            </Button>
          )
        )}
      </div>

      <ResponseFilterChips
        fields={fields}
        answers={answers}
        onChange={changeAnswerFilter}
      />

      {responsesLoading || formLoading ? (
        <div className="space-y-2">
          {Array.from({ length: 6 }).map((_, index) => (
            <Skeleton key={index} className="h-12 w-full rounded-lg" />
          ))}
        </div>
      ) : items.length === 0 ? (
        <EmptyState>
          <EmptyStateIcon>
            <Tray />
          </EmptyStateIcon>
          <EmptyStateTitle>
            {debouncedSearch || answersFiltered
              ? t('responses.noMatches')
              : filter === 'unread'
                ? t('responses.noUnread')
                : t('responses.empty')}
          </EmptyStateTitle>
          <EmptyStateDescription>
            {answersFiltered
              ? t('responses.noMatchesFilterHint')
              : debouncedSearch
                ? t('responses.noMatchesHint')
                : filter === 'unread'
                  ? t('responses.noUnreadHint')
                  : t('responses.emptyHint')}
          </EmptyStateDescription>
        </EmptyState>
      ) : (
        <DataTableFrame>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-10">
                  <Checkbox
                    checked={allSelected}
                    onCheckedChange={() =>
                      setSelectedIds(
                        allSelected
                          ? new Set()
                          : new Set(items.map((item) => item.id)),
                      )
                    }
                    aria-label={t('responses.selectAll')}
                  />
                </TableHead>
                <TableHead>{t('responses.submitted')}</TableHead>
                {severalLocales && (
                  <TableHead>{t('responses.language')}</TableHead>
                )}
                {previewFields.map((field) => (
                  <TableHead key={field.key}>{field.label}</TableHead>
                ))}
                <TableHead className="w-12">
                  <span className="sr-only">{t('list.columns.actions')}</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((item) => {
                const submitted = formatDateTime(item.submitted_at);
                const unread = !item.read_at;
                return (
                  <TableRow
                    key={item.id}
                    data-state={
                      selectedIds.has(item.id) ? 'selected' : undefined
                    }
                    data-unread={unread || undefined}
                    className={cn(
                      'cursor-pointer',
                      unread ? 'font-medium' : 'text-muted-foreground',
                    )}
                    onClick={() => setOpenResponseId(item.id)}
                  >
                    <TableCell onClick={stopRowClick}>
                      <Checkbox
                        checked={selectedIds.has(item.id)}
                        onCheckedChange={() => toggleSelected(item.id)}
                        aria-label={t('responses.select')}
                      />
                    </TableCell>
                    <TableCell className="whitespace-nowrap">
                      <div className="flex items-center gap-2">
                        <span
                          aria-hidden
                          className={cn(
                            'size-1.5 shrink-0 rounded-full',
                            unread && 'bg-violet',
                          )}
                        />
                        <button
                          type="button"
                          aria-label={
                            unread
                              ? t('responses.viewUnread', { date: submitted })
                              : t('responses.view', { date: submitted })
                          }
                          className={cn(
                            'rounded-sm outline-none focus-visible:ring-[3px] focus-visible:ring-ring/35',
                            unread && 'font-semibold',
                          )}
                          onClick={(event) => {
                            event.stopPropagation();
                            setOpenResponseId(item.id);
                          }}
                        >
                          {submitted}
                        </button>
                        {item.is_spam && (
                          <StatusBadge tone="danger">
                            {t('responses.spam')}
                          </StatusBadge>
                        )}
                      </div>
                    </TableCell>
                    {severalLocales && (
                      <TableCell className="font-mono text-xs uppercase text-muted-foreground">
                        {item.locale ?? '—'}
                      </TableCell>
                    )}
                    {previewFields.map((field) => (
                      <TableCell key={field.key}>
                        <ResponseValue
                          field={field}
                          value={item.payload[field.key]}
                          variant="cell"
                        />
                      </TableCell>
                    ))}
                    <TableCell onClick={stopRowClick}>
                      <RowActions>
                        <RowAction
                          label={t('responses.deleteOne')}
                          destructive
                          onClick={() => void handleDeleteResponse(item.id)}
                        >
                          <Trash />
                        </RowAction>
                      </RowActions>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
          <TablePager
            page={page}
            pageSize={RESPONSES_PER_PAGE}
            total={total}
            rows={(count) => t('responses.rows', { count })}
            onPageChange={goToPage}
          />
        </DataTableFrame>
      )}

      <FormResponseDialog
        response={openResponse}
        fields={fields}
        position={
          openIndex >= 0
            ? `${(page - 1) * RESPONSES_PER_PAGE + openIndex + 1} of ${total}`
            : undefined
        }
        onOpenChange={(open) => !open && closeResponse()}
        onPrevious={
          openIndex > 0
            ? () => setOpenResponseId(items[openIndex - 1].id)
            : undefined
        }
        onNext={
          openIndex >= 0 && openIndex < items.length - 1
            ? () => setOpenResponseId(items[openIndex + 1].id)
            : undefined
        }
        onMarkUnread={() => {
          if (!openResponse) return;
          // Close first so opening it does not mark it read again. In the
          // unread view, refetch once the change lands so responses read
          // while the dialog was open leave the list.
          setOpenResponseId(null);
          setResponsesRead.mutate(
            {
              ids: [openResponse.id],
              read: false,
              refreshLists: filter === 'unread',
            },
            { onError: showError },
          );
        }}
        onDelete={() => {
          if (openResponse) void handleDeleteResponse(openResponse.id);
        }}
        deleting={deleteResponse.isPending}
      />
      {exporting && form && (
        <ExportResponsesDialog
          siteId={siteId}
          form={form}
          filters={filters}
          narrowed={
            answersFiltered ||
            Boolean(debouncedSearch || filters.locale) ||
            filter !== 'all'
          }
          total={total}
          showLanguage={severalLocales}
          onClose={() => setExporting(false)}
        />
      )}
      {confirmDeleteDialog}
      {formActions.dialog}
    </Page>
  );
}
