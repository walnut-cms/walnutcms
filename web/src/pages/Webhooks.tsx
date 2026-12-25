import {
  ArrowClockwise,
  Pause,
  Play,
  Plus,
  Trash,
  WebhooksLogo,
} from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { toast } from 'sonner';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { DataTableFrame } from '@/components/ui/data-table-frame';
import { Input } from '@/components/ui/input';
import {
  Page,
  PageActions,
  PageDescription,
  PageHeader,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { StatCard } from '@/components/ui/stat-card';
import { StatusBadge } from '@/components/ui/status-badge';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { useAuth } from '@/contexts/AuthContext';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';
import { useSiteStore } from '@/hooks/useSites';
import {
  useWebhookMutations,
  useWebhookStats,
  useWebhooks,
} from '@/hooks/useWebhooks';
import { i18n } from '@/i18n';
import { hasPermission, type WebhookHealthStatus } from '@/lib/api';
import { formatCount, formatDateTime, formatPercent } from '@/lib/format';
import { errorMessage } from '@/lib/utils';

const healthTones: Record<
  WebhookHealthStatus,
  'success' | 'warning' | 'danger' | 'neutral'
> = {
  healthy: 'success',
  degraded: 'warning',
  failing: 'danger',
  never_used: 'neutral',
};

function lastResult(success?: string, failure?: string) {
  if (!success && !failure) return i18n.t('webhooks:list.noDeliveries');
  if (
    failure &&
    (!success || new Date(failure).getTime() > new Date(success).getTime())
  )
    return i18n.t('webhooks:list.failedAt', { date: formatDateTime(failure) });
  return i18n.t('webhooks:list.succeededAt', { date: formatDateTime(success) });
}

export function Webhooks() {
  const { t } = useTranslation(['webhooks', 'common']);
  const siteId = useSiteStore();
  const { user } = useAuth();
  const canManage = hasPermission(user, 'webhooks:manage');
  const [search, setSearch] = useState('');
  const debouncedSearch = useDebouncedValue(search);
  const [status, setStatus] = useState('all');
  const [health, setHealth] = useState('all');
  const [offset, setOffset] = useState(0);
  const limit = 20;
  const params = {
    search: debouncedSearch,
    status: status === 'all' ? undefined : status,
    health: health === 'all' ? undefined : health,
    limit,
    offset,
  };
  const list = useWebhooks(siteId, params);
  const stats = useWebhookStats(siteId);
  const mutations = useWebhookMutations();
  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();
  const endpoints = list.data?.items ?? [];

  const changeStatus = async (id: string, current: string) => {
    try {
      await mutations.status.mutateAsync({
        siteId,
        webhookId: id,
        action: current === 'active' ? 'pause' : 'resume',
      });
      toast.success(
        current === 'active' ? t('list.paused') : t('list.resumed'),
      );
    } catch (error) {
      toast.error(errorMessage(error, t('list.updateFailed')));
    }
  };

  const remove = async (id: string, name: string) => {
    const confirmed = await confirmDelete({
      title: t('list.deleteTitle', { name }),
      description: t('list.deleteDescription'),
    });
    if (!confirmed) return;
    try {
      await mutations.remove.mutateAsync({ siteId, webhookId: id });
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
        {canManage && (
          <PageActions>
            <Button asChild>
              <Link to="/webhooks/new">
                <Plus className="size-4" /> {t('list.add')}
              </Link>
            </Button>
          </PageActions>
        )}
      </PageHeader>

      <div className="grid grid-cols-2 gap-4 sm:grid-cols-3">
        {[
          {
            key: 'active',
            label: t('list.stats.active'),
            value: formatCount(stats.data?.active_endpoints ?? 0),
          },
          {
            key: 'deliveries',
            label: t('list.stats.deliveries'),
            value: formatCount(stats.data?.deliveries_24h ?? 0),
          },
          {
            key: 'success',
            label: t('list.stats.successRate'),
            value: formatPercent((stats.data?.success_rate ?? 0) / 100),
          },
        ].map(({ key, label, value }) => (
          <StatCard key={key} label={label} value={value} />
        ))}
      </div>

      <div className="flex flex-col gap-3 sm:flex-row">
        <Input
          className="sm:max-w-sm"
          placeholder={t('list.search')}
          value={search}
          onChange={(event) => {
            setSearch(event.target.value);
            setOffset(0);
          }}
        />
        <Select
          value={status}
          onValueChange={(value) => {
            setStatus(value);
            setOffset(0);
          }}
        >
          <SelectTrigger className="w-40">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{t('deliveries.allStatuses')}</SelectItem>
            <SelectItem value="active">{t('list.status.active')}</SelectItem>
            <SelectItem value="paused">{t('list.status.paused')}</SelectItem>
          </SelectContent>
        </Select>
        <Select
          value={health}
          onValueChange={(value) => {
            setHealth(value);
            setOffset(0);
          }}
        >
          <SelectTrigger className="w-40">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{t('list.allHealth')}</SelectItem>
            <SelectItem value="healthy">{t('list.health.healthy')}</SelectItem>
            <SelectItem value="degraded">
              {t('list.health.degraded')}
            </SelectItem>
            <SelectItem value="failing">{t('list.health.failing')}</SelectItem>
            <SelectItem value="never_used">
              {t('list.health.never_used')}
            </SelectItem>
          </SelectContent>
        </Select>
      </div>

      <DataTableFrame>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t('list.columns.endpoint')}</TableHead>
              <TableHead>{t('list.columns.events')}</TableHead>
              <TableHead>{t('list.columns.health')}</TableHead>
              <TableHead>{t('list.columns.lastResult')}</TableHead>
              <TableHead className="w-32" />
            </TableRow>
          </TableHeader>
          <TableBody>
            {list.isLoading ? (
              <TableRow>
                <TableCell colSpan={5} className="h-32 text-center">
                  <ArrowClockwise className="mx-auto size-5 animate-spin" />
                </TableCell>
              </TableRow>
            ) : list.isError ? (
              <TableRow>
                <TableCell
                  colSpan={5}
                  className="h-40 text-center text-destructive"
                >
                  {t('list.loadFailed')}
                </TableCell>
              </TableRow>
            ) : endpoints.length === 0 ? (
              <TableRow>
                <TableCell
                  colSpan={5}
                  className="h-48 text-center text-muted-foreground"
                >
                  <WebhooksLogo className="mx-auto mb-3 size-8" />
                  {search || status !== 'all' || health !== 'all'
                    ? t('list.noMatches')
                    : t('list.empty')}
                </TableCell>
              </TableRow>
            ) : (
              endpoints.map((endpoint) => (
                <TableRow key={endpoint.id}>
                  <TableCell>
                    <Link
                      to={`/webhooks/${endpoint.id}`}
                      className="font-medium hover:underline"
                    >
                      {endpoint.name}
                    </Link>
                    <div className="max-w-xs truncate text-xs text-muted-foreground">
                      {endpoint.url}
                    </div>
                  </TableCell>
                  <TableCell>
                    <div className="flex max-w-sm flex-wrap gap-1">
                      {endpoint.event_types.slice(0, 3).map((event) => (
                        <Badge key={event} variant="outline">
                          {event}
                        </Badge>
                      ))}
                      {endpoint.event_types.length > 3 && (
                        <Badge>+{endpoint.event_types.length - 3}</Badge>
                      )}
                    </div>
                  </TableCell>
                  <TableCell>
                    <StatusBadge tone={healthTones[endpoint.health.status]}>
                      {t(`list.health.${endpoint.health.status}`)}
                    </StatusBadge>
                  </TableCell>
                  <TableCell className="text-sm">
                    {lastResult(
                      endpoint.last_success_at,
                      endpoint.last_failure_at,
                    )}
                  </TableCell>
                  <TableCell>
                    {canManage && (
                      <div className="flex justify-end gap-1">
                        <Button
                          size="icon"
                          variant="ghost"
                          title={
                            endpoint.status === 'active'
                              ? t('list.pause')
                              : t('list.resume')
                          }
                          aria-label={
                            endpoint.status === 'active'
                              ? t('list.pause')
                              : t('list.resume')
                          }
                          onClick={() =>
                            void changeStatus(endpoint.id, endpoint.status)
                          }
                        >
                          {endpoint.status === 'active' ? (
                            <Pause className="size-4" />
                          ) : (
                            <Play className="size-4" />
                          )}
                        </Button>
                        <Button
                          size="icon"
                          variant="ghost"
                          title={t('common:actions.delete')}
                          aria-label={t('common:actions.delete')}
                          onClick={() =>
                            void remove(endpoint.id, endpoint.name)
                          }
                        >
                          <Trash className="size-4" />
                        </Button>
                      </div>
                    )}
                  </TableCell>
                </TableRow>
              ))
            )}
          </TableBody>
        </Table>
      </DataTableFrame>

      {(list.data?.total ?? 0) > limit && (
        <div className="flex justify-end gap-2">
          <Button
            variant="outline"
            disabled={offset === 0}
            onClick={() => setOffset(Math.max(0, offset - limit))}
          >
            {t('common:actions.previous')}
          </Button>
          <Button
            variant="outline"
            disabled={offset + limit >= (list.data?.total ?? 0)}
            onClick={() => setOffset(offset + limit)}
          >
            {t('common:actions.next')}
          </Button>
        </div>
      )}
      {confirmDeleteDialog}
    </Page>
  );
}
