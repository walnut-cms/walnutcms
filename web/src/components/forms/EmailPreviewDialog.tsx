import { useTranslation } from 'react-i18next';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import type { RenderedEmail } from '@/lib/api';

/** Shows an email the way its reader sees it, cut off from the dashboard. */
export function EmailPreviewDialog({
  email,
  onClose,
}: {
  email: RenderedEmail | undefined;
  onClose: () => void;
}) {
  const { t } = useTranslation('forms');
  return (
    <Dialog open={Boolean(email)} onOpenChange={(open) => !open && onClose()}>
      <DialogContent
        className="sm:max-w-2xl"
        onOpenAutoFocus={(event) => {
          // Focus inside the frame would keep Escape from closing the dialog.
          event.preventDefault();
          (event.currentTarget as HTMLElement).focus();
        }}
      >
        <DialogHeader>
          <DialogTitle className="pr-8 wrap-anywhere">
            {email?.subject}
          </DialogTitle>
          <DialogDescription>{t('emails.previewHint')}</DialogDescription>
        </DialogHeader>
        {email && (
          // An empty sandbox turns off scripts, forms and navigation.
          <iframe
            title={t('emails.previewTitle')}
            sandbox=""
            srcDoc={email.html}
            className="h-[min(60vh,34rem)] w-full rounded-lg border border-border bg-white"
          />
        )}
      </DialogContent>
    </Dialog>
  );
}
