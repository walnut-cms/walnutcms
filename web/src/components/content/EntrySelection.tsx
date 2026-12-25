import { Archive, ArrowCounterClockwise, X } from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { useBulkArchiveChange } from '@/hooks/useContent';
import { useUsageConfirm } from '@/hooks/useUsage';
import type { ContentEntry } from '@/lib/api';

export function useEntrySelection(items: ContentEntry[], scope: string) {
  const [selection, setSelection] = useState({ scope, ids: new Set<string>() });
  const bulk = useBulkArchiveChange();
  const select = (ids: string[]) => setSelection({ scope, ids: new Set(ids) });
  if (selection.scope !== scope) select([]);
  // A refetch can replace a row while this page is open.
  const ids = items
    .filter((item) => selection.ids.has(item.id))
    .map((item) => item.id);
  const toggle = (id: string, checked: boolean) => {
    select(checked ? [...ids, id] : ids.filter((value) => value !== id));
  };
  const togglePage = (checked: boolean) =>
    select(checked ? items.map((item) => item.id) : []);
  return { ids, toggle, togglePage, bulk, select };
}

export function EntrySelectionBar({
  siteId,
  typeKey,
  archived,
  selection,
}: {
  siteId: string;
  typeKey: string;
  archived: boolean;
  selection: ReturnType<typeof useEntrySelection>;
}) {
  const { t } = useTranslation(['content', 'common']);
  const { ids, bulk, select } = selection;
  const count = ids.length;
  const Icon = archived ? ArrowCounterClockwise : Archive;
  const label = archived ? t('archive.restore') : t('list.archive');
  const { confirmDelete, dialog } = useConfirmDelete();
  const { confirmArchive } = useUsageConfirm('content', confirmDelete);
  const confirmChange = () =>
    archived
      ? confirmDelete({
          title: t('list.restoreSelected', { count }),
          description: t('list.restoreHint'),
          confirmLabel: label,
          variant: 'default',
        })
      : confirmArchive(ids, {
          title: t('list.archiveSelected', { count }),
          always: { description: t('list.archiveHint') },
        });
  const apply = async () => {
    if (!(await confirmChange())) return;
    bulk.mutate(
      { siteId, typeKey, ids, action: archived ? 'restore' : 'archive' },
      {
        onSuccess(failed) {
          select(failed);
          if (failed.length) {
            toast.error(
              t('list.bulkFailed', { count: failed.length, total: count }),
            );
          } else {
            toast.success(
              archived
                ? t('list.restored', { count })
                : t('list.archived', { count }),
            );
          }
        },
      },
    );
  };
  return (
    <div className="sticky top-16 z-10 flex items-center gap-2 rounded-lg border border-brand/25 bg-brand-soft px-3 py-1.5 lg:top-2">
      <span className="mr-auto text-sm font-medium tabular-nums" role="status">
        {t('list.selected', { count })}
      </span>
      <Button size="sm" disabled={bulk.isPending} onClick={() => void apply()}>
        <Icon />
        {bulk.isPending ? t('common:loading') : label}
      </Button>
      <Button
        variant="ghost"
        size="icon-sm"
        aria-label={t('list.clearSelection')}
        onClick={() => select([])}
        disabled={bulk.isPending}
      >
        <X />
      </Button>
      {dialog}
    </div>
  );
}
