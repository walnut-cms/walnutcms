import { Flask } from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { DataTableFrame } from '@/components/ui/data-table-frame';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { Textarea } from '@/components/ui/textarea';
import { useAuth } from '@/contexts/AuthContext';
import {
  useReplayWebhookDelivery,
  useWebhookDeliveries,
  useWebhookDelivery,
  useWebhookMutations,
} from '@/hooks/useWebhooks';
import { hasPermission, type WebhookDeliveryStatus } from '@/lib/api';
import { formatCount, formatDateTime } from '@/lib/format';
import { errorMessage } from '@/lib/utils';
import { LabeledField } from './LabeledField';

const DELIVERY_STATUSES: readonly WebhookDeliveryStatus[] = [
  'pending',
  'processing',
  'succeeded',
  'failed',
  'canceled',
];

function AttemptExchange({
  label,
  headers,
  bodyPreview,
}: {
  label: 'request' | 'response';
  headers?: Record<string, unknown>;
  bodyPreview?: string;
}) {
  const { t } = useTranslation('webhooks');
  return (
    <>
      <details>
        <summary className="cursor-pointer text-xs font-medium">
          {t(`deliveries.redactedHeaders.${label}`)}
        </summary>
        <pre className="mt-2 max-h-32 overflow-auto rounded-sm bg-muted p-2 text-xs">
          {JSON.stringify(headers ?? {}, null, 2)}
        </pre>
      </details>
      {bodyPreview && (
        <pre className="max-h-32 overflow-auto rounded-sm bg-muted p-2 text-xs">
          {bodyPreview}
        </pre>
      )}
    </>
  );
}

export function WebhookDeliveries({
  siteId,
  webhookId,
  eventTypes,
  testOpen,
  setTestOpen,
}: {
  siteId: string;
  webhookId: string;
  eventTypes: string[];
  testOpen: boolean;
  setTestOpen: (open: boolean) => void;
}) {
  const { t } = useTranslation(['webhooks', 'common']);
  const { user } = useAuth();
  const canReplay = hasPermission(user, 'webhooks:replay');
  const canManage = hasPermission(user, 'webhooks:manage');
  const [status, setStatus] = useState('all');
  const [test, setTest] = useState('all');
  const [offset, setOffset] = useState(0);
  const [selected, setSelected] = useState('');
  const deliveries = useWebhookDeliveries(siteId, webhookId, {
    status: status === 'all' ? undefined : status,
    test: test === 'all' ? undefined : test,
    limit: 20,
    offset,
  });
  const detail = useWebhookDelivery(siteId, webhookId, selected);
  const replay = useReplayWebhookDelivery();
  const mutations = useWebhookMutations();
  const [reason, setReason] = useState('');
  const [replayOpen, setReplayOpen] = useState(false);
  const [testEvent, setTestEvent] = useState(eventTypes[0] || '');

  return (
    <div className="mt-5 space-y-4">
      <div className="flex flex-wrap justify-between gap-3">
        <div className="flex gap-2">
          <Select value={status} onValueChange={setStatus}>
            <SelectTrigger className="w-40">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{t('deliveries.allStatuses')}</SelectItem>
              {DELIVERY_STATUSES.map((value) => (
                <SelectItem key={value} value={value}>
                  {t(`deliveries.status.${value}`)}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <Select value={test} onValueChange={setTest}>
            <SelectTrigger className="w-36">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">{t('deliveries.allEvents')}</SelectItem>
              <SelectItem value="false">{t('deliveries.liveOnly')}</SelectItem>
              <SelectItem value="true">{t('deliveries.testsOnly')}</SelectItem>
            </SelectContent>
          </Select>
        </div>
        {canManage && (
          <Button variant="outline" onClick={() => setTestOpen(true)}>
            <Flask className="size-4" /> {t('deliveries.sendTest')}
          </Button>
        )}
      </div>
      <DataTableFrame>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t('deliveries.columns.event')}</TableHead>
              <TableHead>{t('deliveries.columns.status')}</TableHead>
              <TableHead>{t('deliveries.columns.http')}</TableHead>
              <TableHead>{t('deliveries.columns.duration')}</TableHead>
              <TableHead>{t('deliveries.columns.attempts')}</TableHead>
              <TableHead>{t('deliveries.columns.created')}</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {(deliveries.data?.items ?? []).map((delivery) => (
              <TableRow
                key={delivery.id}
                className="cursor-pointer"
                onClick={() => setSelected(delivery.id)}
              >
                <TableCell>
                  <div>{delivery.event_type}</div>
                  {delivery.test && (
                    <Badge variant="outline">{t('deliveries.test')}</Badge>
                  )}
                </TableCell>
                <TableCell>
                  <Badge>{t(`deliveries.status.${delivery.status}`)}</Badge>
                </TableCell>
                <TableCell>{delivery.last_http_status ?? '—'}</TableCell>
                <TableCell>
                  {delivery.last_duration_ms !== undefined
                    ? t('deliveries.ms', {
                        value: formatCount(delivery.last_duration_ms),
                      })
                    : '—'}
                </TableCell>
                <TableCell>{delivery.attempt_count}</TableCell>
                <TableCell>{formatDateTime(delivery.created_at)}</TableCell>
              </TableRow>
            ))}
            {deliveries.isError && (
              <TableRow>
                <TableCell
                  colSpan={6}
                  className="h-40 text-center text-destructive"
                >
                  {t('deliveries.loadFailed')}
                </TableCell>
              </TableRow>
            )}
            {!deliveries.isLoading &&
              !deliveries.isError &&
              (deliveries.data?.items.length ?? 0) === 0 && (
                <TableRow>
                  <TableCell
                    colSpan={6}
                    className="h-40 text-center text-muted-foreground"
                  >
                    {t('deliveries.empty')}
                  </TableCell>
                </TableRow>
              )}
          </TableBody>
        </Table>
      </DataTableFrame>
      {(deliveries.data?.total ?? 0) > 20 && (
        <div className="flex justify-end gap-2">
          <Button
            variant="outline"
            disabled={offset === 0}
            onClick={() => setOffset(Math.max(0, offset - 20))}
          >
            {t('common:actions.previous')}
          </Button>
          <Button
            variant="outline"
            disabled={offset + 20 >= (deliveries.data?.total ?? 0)}
            onClick={() => setOffset(offset + 20)}
          >
            {t('common:actions.next')}
          </Button>
        </div>
      )}

      <Dialog
        open={Boolean(selected)}
        onOpenChange={(open) => !open && setSelected('')}
      >
        <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-3xl">
          <DialogHeader>
            <DialogTitle>{t('deliveries.detailTitle')}</DialogTitle>
            <DialogDescription>
              {detail.data?.event_type} · {detail.data?.event_id}
            </DialogDescription>
          </DialogHeader>
          {detail.data && (
            <div className="space-y-5">
              <div className="grid gap-3 text-sm sm:grid-cols-3">
                <div>
                  {t('deliveries.detailStatus', {
                    status: t(`deliveries.status.${detail.data.status}`),
                  })}
                </div>
                <div>
                  {t('deliveries.detailAttempts', {
                    count: detail.data.attempt_count,
                  })}
                </div>
                <div>
                  {t('deliveries.detailTarget', {
                    url: detail.data.target_url,
                  })}
                </div>
              </div>
              {detail.data.payload_redacted ? (
                <div className="rounded-lg border p-4 text-sm text-muted-foreground">
                  {t('deliveries.redacted')}
                </div>
              ) : (
                <pre className="max-h-64 overflow-auto rounded-lg border bg-muted/30 p-4 text-xs">
                  {JSON.stringify(detail.data.prepared_payload, null, 2)}
                </pre>
              )}
              <div>
                <h3 className="mb-3 font-medium">{t('deliveries.timeline')}</h3>
                <div className="space-y-3">
                  {detail.data.attempts.map((attempt) => (
                    <div
                      key={attempt.id}
                      className="rounded-lg border p-4 text-sm"
                    >
                      <div className="flex justify-between">
                        <strong>
                          {t('deliveries.attempt', {
                            number: attempt.attempt_number,
                          })}
                        </strong>
                        <span>{attempt.http_status ?? attempt.error_code}</span>
                      </div>
                      <div className="mt-1 text-muted-foreground">
                        {t('deliveries.ms', {
                          value: formatCount(attempt.duration_ms),
                        })}{' '}
                        · {formatDateTime(attempt.started_at)}
                      </div>
                      {!detail.data.payload_redacted && (
                        <div className="mt-3 space-y-2">
                          {attempt.request_body_truncated && (
                            <Badge variant="outline">
                              {t('deliveries.requestTruncated')}
                            </Badge>
                          )}
                          <div className="font-mono text-xs">
                            {t('deliveries.sha', {
                              hash: attempt.request_body_sha256,
                            })}
                          </div>
                          <AttemptExchange
                            label="request"
                            headers={attempt.request_headers}
                            bodyPreview={attempt.request_body_preview}
                          />
                          <AttemptExchange
                            label="response"
                            headers={attempt.response_headers}
                            bodyPreview={attempt.response_body_preview}
                          />
                          {attempt.response_body_truncated && (
                            <Badge variant="outline">
                              {t('deliveries.responseTruncated')}
                            </Badge>
                          )}
                        </div>
                      )}
                    </div>
                  ))}
                </div>
              </div>
            </div>
          )}
          {canReplay && detail.data && (
            <DialogFooter>
              <Button variant="outline" onClick={() => setReplayOpen(true)}>
                {t('deliveries.replay')}
              </Button>
            </DialogFooter>
          )}
        </DialogContent>
      </Dialog>

      <Dialog open={replayOpen} onOpenChange={setReplayOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('deliveries.replay')}</DialogTitle>
            <DialogDescription>
              {t('deliveries.replayDescription')}
            </DialogDescription>
          </DialogHeader>
          <LabeledField label={t('deliveries.reason')}>
            <Textarea
              value={reason}
              maxLength={500}
              onChange={(event) => setReason(event.target.value)}
            />
          </LabeledField>
          <DialogFooter>
            <Button
              disabled={reason.trim().length < 3 || replay.isPending}
              onClick={async () => {
                if (!selected) return;
                try {
                  await replay.mutateAsync({
                    siteId,
                    webhookId,
                    deliveryId: selected,
                    reason: reason.trim(),
                  });
                  setReplayOpen(false);
                  setReason('');
                  toast.success(t('deliveries.replayQueued'));
                } catch (error) {
                  toast.error(
                    errorMessage(error, t('deliveries.replayFailed')),
                  );
                }
              }}
            >
              {t('deliveries.queueReplay')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog open={testOpen} onOpenChange={setTestOpen}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('deliveries.testTitle')}</DialogTitle>
            <DialogDescription>
              {t('deliveries.testDescription')}
            </DialogDescription>
          </DialogHeader>
          <Select value={testEvent} onValueChange={setTestEvent}>
            <SelectTrigger>
              <SelectValue placeholder={t('deliveries.selectEvent')} />
            </SelectTrigger>
            <SelectContent>
              {eventTypes.map((event) => (
                <SelectItem key={event} value={event}>
                  {event}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
          <DialogFooter>
            <Button
              disabled={!testEvent || mutations.test.isPending}
              onClick={async () => {
                try {
                  await mutations.test.mutateAsync({
                    siteId,
                    webhookId,
                    eventType: testEvent,
                  });
                  setTestOpen(false);
                  toast.success(t('deliveries.testQueued'));
                } catch (error) {
                  toast.error(errorMessage(error, t('deliveries.testFailed')));
                }
              }}
            >
              {t('deliveries.sendTest')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
