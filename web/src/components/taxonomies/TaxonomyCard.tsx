import {
  CaretRight,
  MagnifyingGlass,
  PencilSimple,
  Plus,
  TagChevron,
  Translate,
  Trash,
} from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import {
  TermTranslations,
  useHasSeveralLocales,
} from '@/components/localization/EntityTranslations';
import { TermDialog } from '@/components/taxonomies/TermDialog';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  EmptyState,
  EmptyStateDescription,
  EmptyStateIcon,
  EmptyStateTitle,
} from '@/components/ui/empty-state';
import { Input } from '@/components/ui/input';
import { Skeleton } from '@/components/ui/skeleton';
import { TablePager } from '@/components/ui/table-pager';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';
import { usePageBounds } from '@/hooks/usePageBounds';
import { useDeleteTaxonomyTerm, useTaxonomyTerms } from '@/hooks/useTaxonomies';
import type { TaxonomyDefinition, TaxonomyTerm } from '@/lib/api';
import { cn, errorMessage } from '@/lib/utils';

const PAGE_SIZE = 50;

/** A taxonomy and its terms. Give it the taxonomy's ID as its key, so the
 * search and page start over when another taxonomy is shown. */
export function TaxonomyCard({
  siteId,
  taxonomy,
  onConfigure,
  onDelete,
}: {
  siteId: string;
  taxonomy: TaxonomyDefinition;
  onConfigure: () => void;
  onDelete: () => void;
}) {
  const { t } = useTranslation(['taxonomies', 'common']);
  const severalLocales = useHasSeveralLocales(siteId);
  const [search, setSearch] = useState('');
  const query = useDebouncedValue(search).trim();
  const [page, setPage] = useState(1);
  const [termDialog, setTermDialog] = useState<{
    open: boolean;
    term: TaxonomyTerm | null;
  }>({ open: false, term: null });
  const [translatingTerm, setTranslatingTerm] = useState<TaxonomyTerm | null>(
    null,
  );
  const { data, isPending, isError, isPlaceholderData, refetch } =
    useTaxonomyTerms(siteId, taxonomy.key, {
      search: query,
      limit: PAGE_SIZE,
      offset: (page - 1) * PAGE_SIZE,
    });
  const terms = data?.items ?? [];
  const total = data?.total ?? 0;
  usePageBounds(
    page,
    PAGE_SIZE,
    isPlaceholderData ? undefined : data?.total,
    setPage,
  );
  // Placeholder rows belong to the previous search, so their count cannot hide
  // the field while it is in use.
  const searchable = Boolean(
    search || query || isPlaceholderData || total > PAGE_SIZE,
  );

  const deleteTerm = useDeleteTaxonomyTerm();
  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();

  const handleDeleteTerm = async (term: TaxonomyTerm) => {
    const confirmed = await confirmDelete({
      title: t('term.deleteTitle', { name: term.name }),
    });
    if (!confirmed) return;

    try {
      await deleteTerm.mutateAsync({
        siteId,
        taxonomyKey: taxonomy.key,
        termId: term.id,
      });
      toast.success(t('term.deleted'));
    } catch (error) {
      toast.error(errorMessage(error, t('term.deleteFailed')));
    }
  };

  return (
    <>
      <Card>
        <CardHeader className="max-sm:flex max-sm:flex-col max-sm:gap-3">
          <div className="min-w-0 space-y-1">
            <div className="flex flex-wrap items-center gap-2">
              <CardTitle>
                <h2>{taxonomy.name}</h2>
              </CardTitle>
              <span className="text-xs text-muted-foreground">
                {taxonomy.key}
              </span>
              <Badge>{t(`taxonomy.modes.${taxonomy.mode}`)}</Badge>
              {taxonomy.is_system && <Badge>{t('taxonomy.system')}</Badge>}
            </div>
            {taxonomy.description ? (
              <CardDescription className="max-w-2xl">
                {taxonomy.description}
              </CardDescription>
            ) : null}
          </div>
          <CardAction className="flex flex-wrap gap-2">
            <Button variant="outline" size="sm" onClick={onConfigure}>
              <PencilSimple className="h-3.5 w-3.5" />
              {t('taxonomy.configure')}
            </Button>
            {!taxonomy.is_system && (
              <Button variant="destructive" size="sm" onClick={onDelete}>
                <Trash className="h-3.5 w-3.5" />
                {t('common:actions.delete')}
              </Button>
            )}
            <Button
              variant="outline"
              size="sm"
              onClick={() => setTermDialog({ open: true, term: null })}
            >
              <Plus className="h-3.5 w-3.5" />
              {t('term.new')}
            </Button>
          </CardAction>
        </CardHeader>

        <CardContent className="p-0 sm:p-0">
          {searchable && (
            <div className="border-b border-border/70 px-5 py-3 sm:px-6">
              <div className="relative sm:max-w-xs">
                <MagnifyingGlass className="absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted-foreground" />
                <Input
                  type="search"
                  aria-label={t('term.search')}
                  placeholder={t('term.search')}
                  value={search}
                  onChange={(event) => {
                    setSearch(event.target.value);
                    setPage(1);
                  }}
                  className="pl-9"
                />
              </div>
            </div>
          )}
          {isPending ? (
            <div className="space-y-2 p-5 sm:px-6">
              {Array.from({ length: 4 }).map((_, index) => (
                <Skeleton key={index} className="h-12 w-full rounded-md" />
              ))}
            </div>
          ) : isError ? (
            <EmptyState role="alert" className="border-0 bg-transparent">
              <EmptyStateTitle>{t('term.loadFailed')}</EmptyStateTitle>
              <Button
                variant="outline"
                size="sm"
                className="mt-4"
                onClick={() => void refetch()}
              >
                {t('common:actions.retry')}
              </Button>
            </EmptyState>
          ) : terms.length > 0 ? (
            <div className="divide-y divide-border/70">
              {terms.map((term) => (
                <div
                  key={term.id}
                  className={cn(
                    'group flex flex-col gap-3 px-5 py-3.5 transition-colors hover:bg-muted/25 sm:flex-row sm:items-center sm:px-6',
                    term.parent_id && 'sm:pl-12',
                  )}
                >
                  <div className="flex min-w-0 flex-1 items-center gap-3">
                    {term.parent_id ? (
                      <CaretRight className="h-3.5 w-3.5 shrink-0 text-muted-foreground" />
                    ) : (
                      <span className="h-1.5 w-1.5 shrink-0 rounded-full bg-muted-foreground/40" />
                    )}
                    <div className="min-w-0">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-sm font-medium text-foreground">
                          {term.name}
                        </span>
                        <span className="text-xs text-muted-foreground">
                          {term.slug}
                        </span>
                      </div>
                      {term.description ? (
                        <p className="mt-0.5 line-clamp-1 text-sm text-muted-foreground">
                          {term.description}
                        </p>
                      ) : null}
                    </div>
                  </div>
                  <div className="flex shrink-0 gap-1 sm:opacity-0 sm:transition-opacity sm:group-hover:opacity-100 sm:group-focus-within:opacity-100">
                    {severalLocales && (
                      <Button
                        variant="ghost"
                        size="icon"
                        className="h-8 w-8 text-muted-foreground hover:text-foreground"
                        onClick={() => setTranslatingTerm(term)}
                        aria-label={t('translations.title', {
                          name: term.name,
                        })}
                      >
                        <Translate className="h-4 w-4" />
                      </Button>
                    )}
                    <Button
                      variant="ghost"
                      size="icon"
                      className="h-8 w-8 text-muted-foreground hover:text-foreground"
                      onClick={() => setTermDialog({ open: true, term })}
                      aria-label={t('term.editLabel', { name: term.name })}
                    >
                      <PencilSimple className="h-4 w-4" />
                    </Button>
                    <Button
                      variant="ghost"
                      size="icon"
                      className="h-8 w-8 text-muted-foreground hover:bg-destructive-solid/10 hover:text-destructive"
                      onClick={() => handleDeleteTerm(term)}
                      aria-label={t('term.deleteLabel', { name: term.name })}
                    >
                      <Trash className="h-4 w-4" />
                    </Button>
                  </div>
                </div>
              ))}
            </div>
          ) : query ? (
            <EmptyState role="status" className="border-0 bg-transparent">
              <EmptyStateTitle className="max-w-full wrap-anywhere">
                {t('term.noMatch', { query })}
              </EmptyStateTitle>
            </EmptyState>
          ) : (
            <EmptyState className="border-0 bg-transparent">
              <EmptyStateIcon>
                <TagChevron className="h-4 w-4" />
              </EmptyStateIcon>
              <EmptyStateTitle>{t('term.empty')}</EmptyStateTitle>
              <EmptyStateDescription>
                {t('term.emptyHint')}
              </EmptyStateDescription>
            </EmptyState>
          )}
        </CardContent>
        {total > 0 && (
          <TablePager
            page={page}
            pageSize={PAGE_SIZE}
            total={total}
            rows={(count) => t('term.rows', { count })}
            onPageChange={setPage}
          />
        )}
      </Card>

      <TermDialog
        siteId={siteId}
        taxonomy={taxonomy}
        open={termDialog.open}
        term={termDialog.term}
        onOpenChange={(open) =>
          setTermDialog((current) => ({ ...current, open }))
        }
      />
      <Dialog
        open={Boolean(translatingTerm)}
        onOpenChange={(open) => !open && setTranslatingTerm(null)}
      >
        <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>
              {t('translations.title', { name: translatingTerm?.name })}
            </DialogTitle>
            <DialogDescription>{t('translations.intro')}</DialogDescription>
          </DialogHeader>
          {translatingTerm && (
            <TermTranslations
              siteId={siteId}
              taxonomyKey={taxonomy.key}
              term={translatingTerm}
            />
          )}
        </DialogContent>
      </Dialog>
      {confirmDeleteDialog}
    </>
  );
}
