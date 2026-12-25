import {
  ArrowLineUp as ArrowUpFromLine,
  Trash as Trash2,
} from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Badge } from '@/components/ui/badge';
import { Card, CardContent } from '@/components/ui/card';
import { EmptyState, EmptyStateDescription } from '@/components/ui/empty-state';
import {
  Page,
  PageDescription,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import { RowAction, RowActions } from '@/components/ui/row-action';
import { Skeleton } from '@/components/ui/skeleton';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import {
  useArchivedContent,
  useDeleteContentEntry,
  useRestoreArchivedContentEntry,
} from '@/hooks/useContent';
import { useSiteStore } from '@/hooks/useSites';
import { useUsageConfirm } from '@/hooks/useUsage';
import { formatDateTime } from '@/lib/format';
import { errorMessage } from '@/lib/utils';

export function Archive() {
  const { t } = useTranslation(['content', 'common']);
  const siteId = useSiteStore();
  const { data: archive, isLoading } = useArchivedContent(siteId);
  const restoreContentEntry = useRestoreArchivedContentEntry();
  const deleteContentEntry = useDeleteContentEntry();
  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();
  const { confirmDeletion } = useUsageConfirm('content', confirmDelete);

  const handleRestore = async (typeKey: string, entryId: string) => {
    try {
      await restoreContentEntry.mutateAsync({ siteId, typeKey, entryId });
      toast.success(t('archive.restored'));
    } catch (error) {
      toast.error(errorMessage(error, t('archive.restoreFailed')));
    }
  };

  const handleDelete = async (
    typeKey: string,
    entryId: string,
    title: string,
  ) => {
    const confirmed = await confirmDeletion([entryId], {
      title: t('actions.deleteTitle', { title }),
    });
    if (!confirmed) return;

    try {
      await deleteContentEntry.mutateAsync({ siteId, typeKey, entryId });
      toast.success(t('actions.deleted'));
    } catch (error) {
      toast.error(errorMessage(error, t('actions.deleteFailed')));
    }
  };

  return (
    <Page>
      <PageHeading>
        <PageTitle>{t('archive.title')}</PageTitle>
        <PageDescription>{t('archive.description')}</PageDescription>
      </PageHeading>

      {isLoading ? (
        <div className="space-y-3">
          {Array.from({ length: 5 }).map((_, index) => (
            <Skeleton key={index} className="h-24 w-full rounded-lg" />
          ))}
        </div>
      ) : archive && archive.items.length > 0 ? (
        <div className="space-y-3">
          {archive.items.map((entry) => {
            const typeKey = entry.content_type?.key || '';
            return (
              <Card key={entry.id} className="border-border/70">
                <CardContent className="flex items-start justify-between gap-4 p-5">
                  <div className="space-y-2">
                    <div className="flex items-center gap-2">
                      <div className="font-medium">
                        {entry.display_title || t('common:untitled')}
                      </div>
                      <Badge variant="outline">
                        {typeKey || t('archive.content')}
                      </Badge>
                    </div>
                    <div className="text-sm text-muted-foreground">
                      <span>{entry.slug}</span>
                      <span className="mx-2">·</span>
                      <span>
                        {t('archive.archivedAt', {
                          date: formatDateTime(
                            entry.archived_at || entry.updated_at,
                          ),
                        })}
                      </span>
                    </div>
                  </div>
                  <RowActions>
                    <RowAction
                      label={t('archive.restore')}
                      onClick={() => handleRestore(typeKey, entry.id)}
                      disabled={!typeKey}
                    >
                      <ArrowUpFromLine />
                    </RowAction>
                    <RowAction
                      label={t('common:actions.delete')}
                      destructive
                      onClick={() =>
                        void handleDelete(
                          typeKey,
                          entry.id,
                          entry.display_title || t('common:untitled'),
                        )
                      }
                      disabled={!typeKey}
                    >
                      <Trash2 />
                    </RowAction>
                  </RowActions>
                </CardContent>
              </Card>
            );
          })}
        </div>
      ) : (
        <EmptyState>
          <EmptyStateDescription className="mt-0">
            {t('archive.empty')}
          </EmptyStateDescription>
        </EmptyState>
      )}
      {confirmDeleteDialog}
    </Page>
  );
}
