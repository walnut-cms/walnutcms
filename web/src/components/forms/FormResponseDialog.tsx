import {
  CaretLeft,
  CaretRight,
  EnvelopeSimple,
  Trash,
} from '@phosphor-icons/react';
import { type KeyboardEvent, type ReactNode, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { StatusBadge } from '@/components/ui/status-badge';
import type { FormField, FormResponse } from '@/lib/api';
import { formatDateTime, formatDeviceName } from '@/lib/format';
import { ResponseValue } from './ResponseValue';

function DetailRow({
  label,
  children,
}: {
  label: string;
  children: ReactNode;
}) {
  return (
    <div className="grid gap-1 py-3 text-sm sm:grid-cols-[10rem_minmax(0,1fr)] sm:gap-4">
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0">{children}</dd>
    </div>
  );
}

function metaText(meta: FormResponse['meta'], key: string): string {
  const value = meta?.[key];
  return typeof value === 'string' ? value.trim() : '';
}

/**
 * Every answer of one form response, its submission metadata, and controls to
 * step through the responses on the current page, mark this one unread, or
 * delete it.
 */
export function FormResponseDialog({
  response,
  fields,
  position,
  onOpenChange,
  onPrevious,
  onNext,
  onMarkUnread,
  onDelete,
  deleting,
}: {
  response: FormResponse | undefined;
  fields: FormField[];
  /** Where this response sits among all matching responses, e.g. "3 of 13";
   * absent when a link opened one that is not among the loaded ones. */
  position?: string;
  onOpenChange: (open: boolean) => void;
  onPrevious?: () => void;
  onNext?: () => void;
  /** Marks the response unread and closes the dialog, like an inbox. */
  onMarkUnread: () => void;
  onDelete: () => void;
  deleting: boolean;
}) {
  const { t } = useTranslation(['forms', 'common']);
  // Keep the last response while the dialog animates out, so it does not go
  // blank as it closes.
  const [shown, setShown] = useState({ response, position });
  if (
    response &&
    (response !== shown.response || position !== shown.position)
  ) {
    setShown({ response, position });
  }
  const current = response ?? shown.response;
  const currentPosition = response ? position : shown.position;

  // Answers to fields that were removed from the schema after submission are
  // still stored, so show them under their key rather than hiding them.
  const extraKeys = current
    ? Object.keys(current.payload).filter(
        (key) => !fields.some((field) => field.key === key),
      )
    : [];

  const ip = metaText(current?.meta, 'ip');
  const userAgent = metaText(current?.meta, 'user_agent');
  const referer = metaText(current?.meta, 'referer');
  const origin = metaText(current?.meta, 'origin');
  const hasMeta = Boolean(ip || userAgent || referer || origin);

  const handleKeyDown = (event: KeyboardEvent) => {
    if (event.key === 'ArrowLeft' && onPrevious) {
      event.preventDefault();
      onPrevious();
    } else if (event.key === 'ArrowRight' && onNext) {
      event.preventDefault();
      onNext();
    }
  };

  return (
    <Dialog open={Boolean(response)} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl" onKeyDown={handleKeyDown}>
        {current && (
          <>
            <DialogHeader>
              <div className="flex items-center gap-2 pr-8">
                <DialogTitle>{t('responses.response')}</DialogTitle>
                {current.is_spam && (
                  <StatusBadge tone="danger">{t('responses.spam')}</StatusBadge>
                )}
              </div>
              <DialogDescription>
                {currentPosition
                  ? t('responses.submittedPosition', {
                      date: formatDateTime(current.submitted_at),
                      position: currentPosition,
                    })
                  : t('responses.submittedAt', {
                      date: formatDateTime(current.submitted_at),
                    })}
              </DialogDescription>
            </DialogHeader>

            <dl className="-my-3 divide-y divide-border">
              {fields.map((field) => (
                <DetailRow key={field.key} label={field.label}>
                  <ResponseValue
                    field={field}
                    value={current.payload[field.key]}
                    variant="full"
                  />
                </DetailRow>
              ))}
              {extraKeys.map((key) => (
                <DetailRow key={key} label={key}>
                  <ResponseValue value={current.payload[key]} variant="full" />
                </DetailRow>
              ))}
            </dl>

            {hasMeta && (
              <section
                aria-label={t('responses.details')}
                className="space-y-1"
              >
                <h3 className="text-xs font-medium text-muted-foreground">
                  {t('responses.details')}
                </h3>
                <dl className="divide-y divide-border">
                  {ip && (
                    <DetailRow label={t('responses.ipAddress')}>
                      <span className="font-mono text-xs">{ip}</span>
                    </DetailRow>
                  )}
                  {userAgent && (
                    <DetailRow label={t('responses.device')}>
                      <span title={userAgent}>
                        {formatDeviceName(userAgent)}
                      </span>
                    </DetailRow>
                  )}
                  {referer && (
                    <DetailRow label={t('responses.referrer')}>
                      <span className="break-all">{referer}</span>
                    </DetailRow>
                  )}
                  {origin && (
                    <DetailRow label={t('responses.origin')}>
                      <span className="break-all">{origin}</span>
                    </DetailRow>
                  )}
                </dl>
              </section>
            )}

            <DialogFooter className="sm:justify-between">
              <div className="flex gap-2">
                <Button
                  variant="ghost"
                  className="text-muted-foreground hover:bg-destructive-solid/10 hover:text-destructive dark:hover:bg-destructive-solid/15"
                  onClick={onDelete}
                  disabled={deleting}
                >
                  <Trash className="h-4 w-4" />
                  {t('common:actions.delete')}
                </Button>
                <Button
                  variant="ghost"
                  className="text-muted-foreground"
                  onClick={onMarkUnread}
                >
                  <EnvelopeSimple className="h-4 w-4" />
                  {t('responses.markUnread')}
                </Button>
              </div>
              <div className="flex gap-2">
                <Button
                  variant="outline"
                  onClick={onPrevious}
                  disabled={!onPrevious}
                  aria-label={t('responses.previousLabel')}
                >
                  <CaretLeft className="h-4 w-4" />
                  {t('responses.previous')}
                </Button>
                <Button
                  variant="outline"
                  onClick={onNext}
                  disabled={!onNext}
                  aria-label={t('responses.nextLabel')}
                >
                  {t('responses.next')}
                  <CaretRight className="h-4 w-4" />
                </Button>
              </div>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
