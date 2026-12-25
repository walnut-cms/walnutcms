import {
  ArrowSquareOut,
  PencilSimple,
  Plus,
  SquaresFour,
  Trash,
} from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Link, useNavigate } from 'react-router';
import { toast } from 'sonner';
import { normalizeSchema } from '@/components/editor/document';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { DataTableFrame } from '@/components/ui/data-table-frame';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import {
  EmptyState,
  EmptyStateDescription,
  EmptyStateIcon,
  EmptyStateTitle,
} from '@/components/ui/empty-state';
import {
  Page,
  PageActions,
  PageDescription,
  PageHeader,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import { RowMenuButton } from '@/components/ui/row-action';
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
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { useContentTypes, useDeleteContentType } from '@/hooks/useContent';
import { useSiteStore } from '@/hooks/useSites';
import { bindingTaxonomyKey, type ContentType } from '@/lib/api';
import { errorMessage } from '@/lib/utils';

export function ContentTypes() {
  const { t } = useTranslation(['contentTypes', 'common']);
  const siteId = useSiteStore();
  const navigate = useNavigate();
  const {
    data: contentTypes = [],
    isLoading,
    isError,
  } = useContentTypes(siteId);
  const deleteContentType = useDeleteContentType();
  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();

  const handleDelete = async (contentType: ContentType) => {
    const confirmed = await confirmDelete({
      title: t('list.deleteTitle', { name: contentType.name }),
      description: t('list.deleteDescription'),
    });
    if (!confirmed) return;

    try {
      await deleteContentType.mutateAsync({ siteId, typeKey: contentType.key });
      toast.success(t('list.deleted'));
    } catch (error) {
      toast.error(errorMessage(error, t('list.deleteFailed')));
    }
  };

  return (
    <Page>
      <PageHeader>
        <PageHeading>
          <PageTitle>{t('list.title')}</PageTitle>
          <PageDescription>{t('list.description')}</PageDescription>
        </PageHeading>
        <PageActions>
          <Button asChild>
            <Link to="/content-types/new">
              <Plus />
              {t('list.new')}
            </Link>
          </Button>
        </PageActions>
      </PageHeader>

      {isLoading ? (
        <div className="space-y-2">
          {Array.from({ length: 3 }).map((_, index) => (
            <Skeleton key={index} className="h-14 w-full rounded-lg" />
          ))}
        </div>
      ) : isError ? (
        <EmptyState>
          <EmptyStateDescription className="mt-0 text-destructive">
            {t('list.loadFailed')}
          </EmptyStateDescription>
        </EmptyState>
      ) : contentTypes.length === 0 ? (
        <EmptyState>
          <EmptyStateIcon>
            <SquaresFour />
          </EmptyStateIcon>
          <EmptyStateTitle>{t('list.empty')}</EmptyStateTitle>
          <EmptyStateDescription>{t('list.emptyHint')}</EmptyStateDescription>
          <Button asChild variant="outline" size="sm" className="mt-4">
            <Link to="/content-types/new">
              <Plus />
              {t('list.new')}
            </Link>
          </Button>
        </EmptyState>
      ) : (
        <DataTableFrame>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('list.columns.type')}</TableHead>
                <TableHead className="text-right">
                  {t('list.columns.fields')}
                </TableHead>
                <TableHead>{t('list.columns.taxonomies')}</TableHead>
                <TableHead>{t('list.columns.workflow')}</TableHead>
                <TableHead>{t('list.columns.api')}</TableHead>
                <TableHead className="w-12">
                  <span className="sr-only">{t('list.columns.actions')}</span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {contentTypes.map((contentType) => {
                const editPath = `/content-types/${contentType.key}`;
                const fieldCount = normalizeSchema(contentType.schema).fields
                  .length;
                const taxonomyNames = (contentType.taxonomies || []).map(
                  (binding) =>
                    binding.taxonomy_definition?.name ||
                    bindingTaxonomyKey(binding),
                );
                return (
                  <TableRow
                    key={contentType.id}
                    className="cursor-pointer"
                    onClick={() => navigate(editPath)}
                  >
                    <TableCell>
                      <div className="flex items-center gap-2">
                        <Link
                          to={editPath}
                          className="rounded-sm font-medium outline-none hover:underline focus-visible:ring-[3px] focus-visible:ring-ring/35"
                          onClick={(event) => event.stopPropagation()}
                        >
                          {contentType.name}
                        </Link>
                        {contentType.is_system && (
                          <Badge>{t('list.builtin')}</Badge>
                        )}
                      </div>
                      <div className="flex min-w-0 items-center gap-2 text-xs text-muted-foreground">
                        <code className="font-mono">{contentType.key}</code>
                        {contentType.description && (
                          <>
                            <span aria-hidden="true">·</span>
                            <span className="max-w-sm truncate">
                              {contentType.description}
                            </span>
                          </>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="text-right tabular-nums">
                      {fieldCount}
                    </TableCell>
                    <TableCell>
                      {taxonomyNames.length > 0 ? (
                        <div className="flex max-w-xs flex-wrap gap-1">
                          {taxonomyNames.map((name) => (
                            <Badge key={name} variant="outline">
                              {name}
                            </Badge>
                          ))}
                        </div>
                      ) : (
                        <span className="text-muted-foreground">
                          {t('list.none')}
                        </span>
                      )}
                    </TableCell>
                    <TableCell className="whitespace-nowrap">
                      {contentType.workflow?.name || (
                        <span className="text-muted-foreground">—</span>
                      )}
                    </TableCell>
                    <TableCell>
                      <StatusBadge
                        tone={contentType.is_public ? 'success' : 'neutral'}
                      >
                        {contentType.is_public
                          ? t('list.public')
                          : t('list.adminOnly')}
                      </StatusBadge>
                    </TableCell>
                    <TableCell onClick={(event) => event.stopPropagation()}>
                      <DropdownMenu>
                        <DropdownMenuTrigger asChild>
                          <RowMenuButton
                            label={t('list.actionsFor', {
                              name: contentType.name,
                            })}
                          />
                        </DropdownMenuTrigger>
                        <DropdownMenuContent align="end">
                          <DropdownMenuItem onClick={() => navigate(editPath)}>
                            <PencilSimple />
                            {contentType.is_system
                              ? t('list.view')
                              : t('common:actions.edit')}
                          </DropdownMenuItem>
                          <DropdownMenuItem
                            onClick={() =>
                              navigate(`/content/${contentType.key}`)
                            }
                          >
                            <ArrowSquareOut />
                            {t('list.viewEntries')}
                          </DropdownMenuItem>
                          {!contentType.is_system && (
                            <>
                              <DropdownMenuSeparator />
                              <DropdownMenuItem
                                variant="destructive"
                                onClick={() => void handleDelete(contentType)}
                              >
                                <Trash />
                                {t('common:actions.delete')}
                              </DropdownMenuItem>
                            </>
                          )}
                        </DropdownMenuContent>
                      </DropdownMenu>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </DataTableFrame>
      )}
      {confirmDeleteDialog}
    </Page>
  );
}
