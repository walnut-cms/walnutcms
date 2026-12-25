import { ArrowSquareOut, Eye, Spinner } from '@phosphor-icons/react';
import { memo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from '@/components/ui/popover';
import { createPreviewLink } from '@/hooks/useLocalization';
import type { PreviewAvailability, PreviewUnavailableReason } from '@/lib/api';
import { errorMessage } from '@/lib/utils';

/** Where each missing piece of preview setup is fixed. */
function fixPath(
  reason: PreviewUnavailableReason,
  siteId: string,
  typeKey: string,
) {
  switch (reason) {
    case 'no_preview_url':
      return `/sites/${siteId}/preview`;
    case 'no_api_key':
      return `/sites/${siteId}/api-keys`;
    case 'no_preview_path':
    case 'type_not_public':
      return `/content-types/${typeKey}`;
  }
}

type PreviewButtonProps = {
  siteId: string;
  typeKey: string;
  entryId: string;
  availability?: PreviewAvailability;
  /**
   * Saves unsaved edits first, so the preview shows what is on screen.
   * Resolves false when saving failed, which cancels the preview.
   */
  saveFirst: () => Promise<boolean>;
};

/**
 * Opens the entry's newest version on the site's frontend in a new tab. When
 * preview is not set up, the button explains what is missing instead.
 * Memoized: pass a stable saveFirst.
 */
export const PreviewButton = memo(function PreviewButton({
  siteId,
  typeKey,
  entryId,
  availability,
  saveFirst,
}: PreviewButtonProps) {
  const { t } = useTranslation(['content', 'common']);
  const [opening, setOpening] = useState(false);

  if (!availability) return null;

  if (!availability.available) {
    const reason = availability.reason ?? 'no_preview_url';
    return (
      <Popover>
        <PopoverTrigger asChild>
          <Button variant="ghost" className="text-muted-foreground">
            <Eye aria-hidden="true" />
            {t('preview.button')}
          </Button>
        </PopoverTrigger>
        <PopoverContent align="end" className="w-72 space-y-2 text-sm">
          <p className="font-medium">{t('preview.unavailableTitle')}</p>
          <p className="text-muted-foreground">
            {t(`preview.unavailable.${reason}`)}
          </p>
          <Link
            to={fixPath(reason, siteId, typeKey)}
            className="inline-flex items-center gap-1 font-medium underline underline-offset-4"
          >
            {t(`preview.fix.${reason}`)}
          </Link>
        </PopoverContent>
      </Popover>
    );
  }

  const open = async () => {
    // The tab opens while the click still counts as the person's own, or
    // pop-up blockers stop it; the URL arrives once the link is minted.
    const tab = window.open('about:blank', '_blank');
    if (!tab) {
      toast.error(t('preview.blocked'));
      return;
    }
    tab.opener = null;
    setOpening(true);
    try {
      if (!(await saveFirst())) {
        tab.close();
        return;
      }
      const link = await createPreviewLink(siteId, typeKey, entryId);
      tab.location.href = link.url;
    } catch (error) {
      tab.close();
      toast.error(errorMessage(error, t('preview.failed')));
    } finally {
      setOpening(false);
    }
  };

  return (
    <Button variant="ghost" onClick={() => void open()} disabled={opening}>
      {opening ? (
        <Spinner className="animate-spin" aria-hidden="true" />
      ) : (
        <ArrowSquareOut aria-hidden="true" />
      )}
      {t('preview.button')}
      <span className="sr-only">{t('common:opensInNewTab')}</span>
    </Button>
  );
});
