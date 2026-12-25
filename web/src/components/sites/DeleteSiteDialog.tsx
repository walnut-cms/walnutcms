import { useState } from 'react';
import { Trans, useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { useDeleteSite } from '@/hooks/useSites';
import { i18n } from '@/i18n';
import type { ApiError, SiteSummary } from '@/lib/api';
import { formatCount } from '@/lib/format';
import { errorMessage } from '@/lib/utils';

type SiteDeleteBlocker = { kind: string; count: number };

/** The catalog label for a blocker kind; unknown kinds show their key. */
function blockerLabel(kind: string): string {
  const key = `sites:delete.blockers.${kind}`;
  return i18n.exists(key)
    ? i18n.t(key as 'sites:delete.blockers.assets')
    : kind;
}

function formatBlockers(blockers: SiteDeleteBlocker[]): string[] {
  return blockers
    .filter(
      (blocker) =>
        typeof blocker?.kind === 'string' &&
        typeof blocker?.count === 'number' &&
        blocker.count > 0,
    )
    .map(({ kind, count }) =>
      i18n.t('sites:delete.blockerCount', {
        label: blockerLabel(kind),
        count: formatCount(count),
      }),
    );
}

/**
 * Deletes a site after the person types its ID or name. The server only
 * deletes empty sites; when it refuses, the dialog lists what the site still
 * holds and offers to deactivate it instead.
 */
export function DeleteSiteDialog({
  site,
  onClose,
  onDeleted,
  onDeactivate,
}: {
  /** The site to delete; the dialog is open while it is set. */
  site: SiteSummary | null;
  onClose: () => void;
  onDeleted?: () => void;
  onDeactivate: (site: SiteSummary) => void;
}) {
  const { t } = useTranslation(['sites', 'common']);
  const deleteSite = useDeleteSite();
  const [confirmValue, setConfirmValue] = useState('');
  const [blockers, setBlockers] = useState<string[]>([]);
  // Kept after closing so the dialog does not go blank while it animates out.
  const [shown, setShown] = useState<SiteSummary | null>(site);
  const [previous, setPrevious] = useState<SiteSummary | null>(site);
  if (site !== previous) {
    setPrevious(site);
    if (site) {
      // Opening, or a refetch of the open site. Only a newly opened site
      // starts over; a refetch keeps what the person typed.
      if (site.id !== previous?.id) {
        setConfirmValue('');
        setBlockers([]);
      }
      setShown(site);
    }
  }

  const typed = confirmValue.trim();
  const confirmMatches =
    shown !== null && (typed === shown.id || typed === shown.name);
  const isBlocked = blockers.length > 0;

  const handleDelete = () => {
    if (!shown || !confirmMatches) return;
    deleteSite.mutate(shown.id, {
      onSuccess: () => {
        toast.success(t('delete.deleted'));
        onClose();
        onDeleted?.();
      },
      onError: (error: Error) => {
        const apiError = error as ApiError;
        if (apiError.code === 'site_not_empty') {
          const raw = apiError.details?.blockers;
          setBlockers(
            Array.isArray(raw)
              ? formatBlockers(raw as SiteDeleteBlocker[])
              : [],
          );
          toast.error(t('delete.notEmptyToast'));
          return;
        }
        toast.error(errorMessage(error));
      },
    });
  };

  return (
    <AlertDialog
      open={site !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle className="break-words">
            {isBlocked
              ? t('delete.notEmpty')
              : t('delete.title', { name: shown?.name ?? '' })}
          </AlertDialogTitle>
          <AlertDialogDescription asChild>
            <div className="space-y-3 text-sm text-muted-foreground">
              {isBlocked ? (
                <>
                  <p>{t('delete.blockedDescription')}</p>
                  <ul className="list-disc space-y-1 pl-5">
                    {blockers.map((item) => (
                      <li key={item}>{item}</li>
                    ))}
                  </ul>
                </>
              ) : (
                <>
                  <p>{t('delete.description')}</p>
                  <p>
                    <Trans
                      t={t}
                      i18nKey="delete.typeToConfirm"
                      values={{ id: shown?.id, name: shown?.name }}
                      components={{ strong: <strong /> }}
                    />
                  </p>
                </>
              )}
            </div>
          </AlertDialogDescription>
        </AlertDialogHeader>
        {!isBlocked && (
          <div className="space-y-2">
            <Label htmlFor="site-delete-confirm">
              {t('delete.confirmLabel')}
            </Label>
            <Input
              id="site-delete-confirm"
              value={confirmValue}
              onChange={(event) => setConfirmValue(event.target.value)}
              placeholder={shown?.id}
              autoComplete="off"
              spellCheck={false}
            />
          </div>
        )}
        <AlertDialogFooter>
          <AlertDialogCancel>{t('common:actions.cancel')}</AlertDialogCancel>
          {isBlocked ? (
            <AlertDialogAction
              onClick={() => {
                if (shown) onDeactivate(shown);
                onClose();
              }}
            >
              {t('lifecycle.deactivate')}
            </AlertDialogAction>
          ) : (
            <AlertDialogAction
              variant="destructive"
              disabled={!confirmMatches || deleteSite.isPending}
              onClick={(event) => {
                event.preventDefault();
                handleDelete();
              }}
            >
              {deleteSite.isPending
                ? t('delete.deleting')
                : t('lifecycle.delete')}
            </AlertDialogAction>
          )}
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
