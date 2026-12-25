import { useState } from 'react';
import { toast } from 'sonner';
import { DeleteSiteDialog } from '@/components/sites/DeleteSiteDialog';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { useUpdateSite } from '@/hooks/useSites';
import { i18n } from '@/i18n';
import type { SiteSummary } from '@/lib/api';
import { errorMessage } from '@/lib/utils';

/**
 * The lifecycle actions a site offers wherever it is shown: activate,
 * deactivate and delete. Render `dialog` once in the calling component; it
 * holds the confirmations.
 */
export function useSiteActions() {
  const updateSite = useUpdateSite();
  const { confirmDelete, dialog: confirmDialog } = useConfirmDelete();
  const [deleteTarget, setDeleteTarget] = useState<{
    site: SiteSummary;
    onDeleted?: () => void;
  } | null>(null);

  const setActive = (site: SiteSummary, isActive: boolean) =>
    updateSite.mutate(
      { siteId: site.id, input: { is_active: isActive } },
      {
        onSuccess: () =>
          toast.success(
            i18n.t(
              isActive
                ? 'sites:lifecycle.activated'
                : 'sites:lifecycle.deactivated',
            ),
          ),
        onError: (error: Error) => toast.error(errorMessage(error)),
      },
    );

  const toggleActive = async (site: SiteSummary) => {
    if (site.is_active) {
      const confirmed = await confirmDelete({
        title: i18n.t('sites:lifecycle.deactivateTitle', { name: site.name }),
        description: i18n.t('sites:lifecycle.deactivateDescription'),
        confirmLabel: i18n.t('sites:lifecycle.deactivate'),
      });
      if (!confirmed) return;
    }
    setActive(site, !site.is_active);
  };

  const remove = (site: SiteSummary, onDeleted?: () => void) =>
    setDeleteTarget({ site, onDeleted });

  const dialog = (
    <>
      {confirmDialog}
      <DeleteSiteDialog
        site={deleteTarget?.site ?? null}
        onClose={() => setDeleteTarget(null)}
        onDeleted={deleteTarget?.onDeleted}
        onDeactivate={(site) => setActive(site, false)}
      />
    </>
  );

  return {
    toggleActive,
    remove,
    dialog,
    isUpdating: updateSite.isPending,
  };
}
