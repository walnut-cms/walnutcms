import {
  ArrowClockwise,
  DownloadSimple,
  MagnifyingGlass,
} from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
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
import { Skeleton } from '@/components/ui/skeleton';
import { StatusBadge } from '@/components/ui/status-badge';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { UserAvatar } from '@/components/ui/user-avatar';
import { useAuditLogs } from '@/hooks/useAuditLogs';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';
import { useSelectedSite } from '@/hooks/useSites';
import { hasAnyPermission } from '@/lib/api';
import {
  AUDIT_ACTIONS,
  AUDIT_ENTITY_TYPES,
  auditActionLabel,
  auditActorName,
  auditEntityLabel,
  auditEventDescription,
  auditEventDetails,
  auditTargetLabel,
} from '@/lib/audit';
import { formatDateTime, formatRelativeTime } from '@/lib/format';

const PAGE_SIZE = 50;

const DESTRUCTIVE_ACTIONS = new Set(['delete', 'reject', 'unpublish']);
const POSITIVE_ACTIONS = new Set(['create', 'publish', 'approve', 'restore']);

function actionTone(action: string) {
  if (DESTRUCTIVE_ACTIONS.has(action)) return 'danger' as const;
  if (POSITIVE_ACTIONS.has(action)) return 'success' as const;
  return 'neutral' as const;
}

export function AuditLog() {
  const { t } = useTranslation('audit');
  const { siteId, site: selectedSite } = useSelectedSite();
  const canViewAudit = hasAnyPermission(
    selectedSite,
    'audit:view_own',
    'audit:view_all',
  );
  const [search, setSearch] = useState('');
  const debouncedSearch = useDebouncedValue(search);
  const [action, setAction] = useState('all');
  const [entityType, setEntityType] = useState('all');

  const { data, isLoading, isFetching, refetch } = useAuditLogs(
    {
      siteId,
      search: debouncedSearch || undefined,
      action: action === 'all' ? undefined : action,
      entityType: entityType === 'all' ? undefined : entityType,
      limit: PAGE_SIZE,
    },
    { enabled: Boolean(selectedSite) && canViewAudit },
  );

  if (!canViewAudit) {
    return (
      <Page>
        <PageHeading>
          <PageTitle>{t('page.title')}</PageTitle>
          <PageDescription>{t('page.noPermission')}</PageDescription>
        </PageHeading>
      </Page>
    );
  }

  const logs = data?.items ?? [];

  const exportCsv = () => {
    const header = [
      'actor',
      'event',
      'details',
      'action',
      'entity_type',
      'entity_id',
      'ip',
      'time',
    ];
    const rows = logs.map((log) => [
      auditActorName(log),
      auditEventDescription(log),
      auditEventDetails(log) ?? '',
      log.action,
      log.entity_type,
      log.entity_id ?? '',
      log.ip_address ?? '',
      log.created_at,
    ]);
    const csv = [header, ...rows]
      .map((row) =>
        row.map((cell) => `"${String(cell).replace(/"/g, '""')}"`).join(','),
      )
      .join('\n');
    const blob = new Blob([csv], { type: 'text/csv' });
    const url = URL.createObjectURL(blob);
    const link = document.createElement('a');
    link.href = url;
    link.download = `audit-log-${siteId}.csv`;
    link.click();
    URL.revokeObjectURL(url);
  };

  return (
    <Page>
      <PageHeader>
        <PageHeading>
          <PageTitle>{t('page.title')}</PageTitle>
          <PageDescription>{t('page.description')}</PageDescription>
        </PageHeading>
        <PageActions>
          <Button
            variant="outline"
            onClick={exportCsv}
            disabled={logs.length === 0}
          >
            <DownloadSimple className="h-4 w-4" />
            {t('page.export')}
          </Button>
          <Button
            variant="outline"
            size="icon"
            aria-label={t('page.refresh')}
            onClick={() => refetch()}
            disabled={isFetching}
          >
            <ArrowClockwise
              className={isFetching ? 'h-4 w-4 animate-spin' : 'h-4 w-4'}
            />
          </Button>
        </PageActions>
      </PageHeader>

      <div className="flex flex-wrap items-center gap-3">
        <div className="relative max-w-xs flex-1">
          <MagnifyingGlass className="absolute left-3 top-1/2 -translate-y-1/2 h-4 w-4 text-muted-foreground" />
          <Input
            placeholder={t('page.search')}
            value={search}
            onChange={(e) => setSearch(e.target.value)}
            className="pl-9 h-9"
          />
        </div>
        <Select value={action} onValueChange={setAction}>
          <SelectTrigger className="w-44">
            <SelectValue placeholder={t('page.allActions')} />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{t('page.allActions')}</SelectItem>
            {AUDIT_ACTIONS.map((a) => (
              <SelectItem key={a} value={a}>
                {auditActionLabel(a)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select value={entityType} onValueChange={setEntityType}>
          <SelectTrigger className="w-44">
            <SelectValue placeholder={t('page.allTypes')} />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{t('page.allTypes')}</SelectItem>
            {AUDIT_ENTITY_TYPES.map((type) => (
              <SelectItem key={type} value={type}>
                {auditEntityLabel(type)}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
      </div>

      {isLoading ? (
        <div className="space-y-2">
          {Array.from({ length: 8 }).map((_, i) => (
            <Skeleton key={i} className="h-12 w-full rounded-lg" />
          ))}
        </div>
      ) : logs.length === 0 ? (
        <div className="rounded-xl border border-dashed border-border/80 px-6 py-14 text-center">
          <p className="text-sm text-muted-foreground">{t('page.empty')}</p>
        </div>
      ) : (
        <DataTableFrame>
          <Table className="table-fixed min-w-[900px]">
            <TableHeader>
              <TableRow>
                <TableHead className="w-[150px]">
                  {t('page.columns.actor')}
                </TableHead>
                <TableHead>{t('page.columns.event')}</TableHead>
                <TableHead className="w-[190px]">
                  {t('page.columns.target')}
                </TableHead>
                <TableHead className="w-[110px]">
                  {t('page.columns.ip')}
                </TableHead>
                <TableHead className="w-[170px] text-right">
                  {t('page.columns.time')}
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {logs.map((log) => {
                const details = auditEventDetails(log);
                return (
                  <TableRow key={log.id}>
                    <TableCell className="overflow-hidden">
                      <div className="flex min-w-0 items-center gap-2">
                        <UserAvatar name={auditActorName(log)} size="sm" />
                        <span
                          className="truncate text-sm"
                          title={auditActorName(log)}
                        >
                          {auditActorName(log)}
                        </span>
                      </div>
                    </TableCell>
                    <TableCell className="overflow-hidden">
                      <div className="min-w-0 space-y-0.5">
                        <div className="flex min-w-0 items-center gap-2">
                          <span
                            className="truncate text-sm font-medium"
                            title={auditEventDescription(log)}
                          >
                            {auditEventDescription(log)}
                          </span>
                          <StatusBadge tone={actionTone(log.action)}>
                            {auditActionLabel(log.action)}
                          </StatusBadge>
                        </div>
                        {details && (
                          <p
                            className="block max-w-full truncate text-xs text-muted-foreground"
                            title={details}
                          >
                            {details}
                          </p>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="overflow-hidden">
                      <div className="min-w-0">
                        <p
                          className="truncate text-sm"
                          title={auditTargetLabel(log)}
                        >
                          {auditTargetLabel(log)}
                        </p>
                        {log.entity_id && (
                          <p
                            className="mt-0.5 truncate text-xs text-muted-foreground"
                            title={log.entity_id}
                          >
                            {log.entity_id}
                          </p>
                        )}
                      </div>
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {log.ip_address || '—'}
                    </TableCell>
                    <TableCell
                      className="whitespace-nowrap text-right text-sm text-muted-foreground"
                      title={formatDateTime(log.created_at)}
                    >
                      {formatRelativeTime(log.created_at)}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </DataTableFrame>
      )}
    </Page>
  );
}
