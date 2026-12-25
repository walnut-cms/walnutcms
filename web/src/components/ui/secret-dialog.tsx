import { Copy } from '@phosphor-icons/react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from './button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from './dialog';

/**
 * Shows a secret that the server returns only once, such as an API key or a
 * signing secret. It stays open until the person has copied the value and
 * confirmed, so the value is not lost to a stray click or Escape.
 */
export function SecretDialog({
  secret,
  title,
  description,
  copyLabel,
  acknowledgeLabel,
  copied,
  onCopied,
  onAcknowledge,
}: {
  secret: string;
  title: string;
  description: ReactNode;
  copyLabel?: string;
  acknowledgeLabel?: string;
  copied: boolean;
  onCopied: () => void;
  onAcknowledge: () => void;
}) {
  const { t } = useTranslation();
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(secret);
    } catch {
      // The value stays selectable, so the person can still copy it by hand.
      toast.error(t('copy.failed'));
    }
    onCopied();
  };

  return (
    <Dialog open={Boolean(secret)}>
      <DialogContent
        showCloseButton={false}
        onEscapeKeyDown={(event) => event.preventDefault()}
        onPointerDownOutside={(event) => event.preventDefault()}
      >
        <DialogHeader>
          <DialogTitle>{title}</DialogTitle>
          <DialogDescription>{description}</DialogDescription>
        </DialogHeader>
        <div className="flex gap-2 rounded-lg border bg-muted/40 p-3 font-mono text-sm">
          <code className="min-w-0 flex-1 break-all select-all">{secret}</code>
          <Button
            size="icon"
            aria-label={copyLabel ?? t('secret.copy')}
            variant="ghost"
            onClick={() => void copy()}
          >
            <Copy className="size-4" />
          </Button>
        </div>
        <DialogFooter>
          <Button disabled={!copied} onClick={onAcknowledge}>
            {acknowledgeLabel ?? t('secret.acknowledge')}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
