import {
  Archive,
  ArrowCounterClockwise,
  CaretRight,
  CheckCircle,
  DownloadSimple,
  NotePencil as FilePenLine,
  FileText,
  Globe,
  ImageSquare,
  PencilSimpleLine,
  Plus,
  SquaresFour,
  Stack,
  Trash,
} from '@phosphor-icons/react';
import { useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { Trans, useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import {
  type DonutSegment,
  StatusDonut,
} from '@/components/charts/status-donut';
import { transitionActionIcon } from '@/components/editor/transitionPresentation';
import { ALL_LOCALES } from '@/components/localization/LocaleSelect';
import { Button } from '@/components/ui/button';
import {
  Card,
  CardAction,
  CardContent,
  CardHeader,
  CardHeading,
} from '@/components/ui/card';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import {
  EmptyState,
  EmptyStateDescription,
  EmptyStateIcon,
  EmptyStateTitle,
} from '@/components/ui/empty-state';
import { Notice } from '@/components/ui/notice';
import {
  Page,
  PageActions,
  PageDescription,
  PageHeader,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import { Skeleton } from '@/components/ui/skeleton';
import { StatCard } from '@/components/ui/stat-card';
import { StatusBadge } from '@/components/ui/status-badge';
import { useAuth } from '@/contexts/AuthContext';
import { useAssets } from '@/hooks/useAssets';
import { useAuditLogs } from '@/hooks/useAuditLogs';
import { useContentTypes } from '@/hooks/useContent';
import { useSelectedSite } from '@/hooks/useSites';
import { useAvailableUpdate } from '@/hooks/useSystemUpdate';
import {
  type AuditLog,
  adminUrl,
  api,
  type ContentEntry,
  type ContentType,
  hasAnyPermission,
} from '@/lib/api';
import { auditActorName, auditEventPredicate } from '@/lib/audit';
import { contentListHref } from '@/lib/contentList';
import { contentStagePresentation } from '@/lib/contentStatus';
import {
  formatCount,
  formatDateTime,
  formatPercent,
  formatRelativeTime,
} from '@/lib/format';
import { queryKeys } from '@/lib/queryKeys';
import { cn } from '@/lib/utils';

const ACTIVITY_LIMIT = 5;

type RecentEntry = ContentEntry & { contentType: ContentType };

interface ContentDashboard {
  total: number;
  stage_counts: Record<string, number>;
  recent: ContentEntry[];
  my_recent: ContentEntry[];
}

function EntryRow({ entry }: { entry: RecentEntry }) {
  const { t } = useTranslation('common');
  const title = entry.display_title || entry.slug || t('untitled');
  const stage = entry.current_stage_key || 'draft';
  const stagePresentation = contentStagePresentation(stage);
  return (
    <Link
      to={`/content/${entry.contentType.key}/${entry.id}`}
      className="group -mx-2 flex items-center gap-3 rounded-lg px-2 py-2 transition-colors hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      <FileText className="hidden size-5 shrink-0 text-muted-foreground sm:block" />
      <div className="min-w-0 flex-1">
        <p title={title} className="truncate text-sm font-medium leading-tight">
          {title}
        </p>
        <p className="mt-0.5 truncate text-xs text-muted-foreground">
          {entry.contentType.name}
          {entry.contentType.is_localized &&
            entry.locale &&
            ` · ${entry.locale}`}
          <span className="sm:hidden">
            {' '}
            · {formatRelativeTime(entry.updated_at)}
          </span>
        </p>
      </div>
      <time
        dateTime={entry.updated_at}
        title={formatDateTime(entry.updated_at)}
        className="hidden shrink-0 text-xs text-muted-foreground sm:block"
      >
        {formatRelativeTime(entry.updated_at)}
      </time>
      <span className="flex shrink-0 justify-end sm:w-24">
        <StatusBadge tone={stagePresentation.tone} className="max-w-24">
          <span className="truncate" title={stagePresentation.label}>
            {stagePresentation.label}
          </span>
        </StatusBadge>
      </span>
      <CaretRight className="h-4 w-4 shrink-0 text-muted-foreground transition-[color,transform] group-hover:translate-x-0.5 group-hover:text-muted-foreground" />
    </Link>
  );
}

const activityIcons = new Map([
  ['delete', Trash],
  ['archive', Archive],
  ['create', Plus],
  ['restore', ArrowCounterClockwise],
]);

/** A workflow step shows the same icon as its button in the editor. */
function activityIcon(log: AuditLog) {
  if (log.action === 'transition') {
    const path = log.new_values?.path;
    const stage = log.new_values?.stage;
    return transitionActionIcon({
      key:
        (typeof path === 'string' &&
          path.match(/\/transitions\/([^/]+)/)?.[1]) ||
        '',
      to_stage_key: typeof stage === 'string' ? stage : '',
    });
  }
  return activityIcons.get(log.action) ?? PencilSimpleLine;
}

function ActivityRow({ log, types }: { log: AuditLog; types: ContentType[] }) {
  const path = log.new_values?.path;
  const typeKey =
    log.entity_type === 'content' && typeof path === 'string'
      ? path.match(/\/content\/([^/]+)/)?.[1]
      : undefined;
  const collection =
    types.find((type) => type.key === typeKey)?.name ?? typeKey;
  const Icon = activityIcon(log);
  const actor = auditActorName(log);
  const event = auditEventPredicate(log);
  return (
    <li className="flex items-center gap-3 py-2.5">
      <Icon aria-hidden className="size-4 shrink-0 text-muted-foreground" />
      <div className="min-w-0 flex-1 text-sm">
        <p title={`${actor} ${event}`} className="truncate">
          <span className="font-medium">{actor}</span> {event}
        </p>
        {collection && (
          <p className="truncate text-xs text-muted-foreground">{collection}</p>
        )}
      </div>
      <time
        className="shrink-0 text-xs text-muted-foreground"
        dateTime={log.created_at}
        title={formatDateTime(log.created_at)}
      >
        {formatRelativeTime(log.created_at)}
      </time>
    </li>
  );
}

function StageLink({
  segment,
  total,
  types,
}: {
  segment: DonutSegment;
  total: number;
  types: ContentType[];
}) {
  const { stage, label, color, value } = segment;
  const ratio = total > 0 ? value / total : 0;
  // A translatable type lists every language, so the count matches the chart.
  const target = (type: ContentType) =>
    contentListHref(type.key, {
      stage,
      locale: type.is_localized ? ALL_LOCALES : undefined,
    });
  const row = (
    <>
      <span
        className="size-2.5 shrink-0 rounded-full"
        style={{ backgroundColor: color }}
      />
      <span className="min-w-0 flex-1 truncate">{label}</span>
      <span className="text-xs tabular-nums text-muted-foreground">
        {formatPercent(ratio)}
      </span>
      <span className="min-w-8 text-right font-medium tabular-nums">
        {formatCount(value)}
      </span>
      {types.length > 0 && (
        <CaretRight className="size-3 text-muted-foreground" />
      )}
    </>
  );
  const style =
    'flex w-full items-center gap-2 rounded-lg px-2 py-2 text-left text-sm focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring';
  if (!types.length) return <div className={style}>{row}</div>;
  if (types.length === 1)
    return (
      <Link className={style} to={target(types[0])}>
        {row}
      </Link>
    );
  return (
    <DropdownMenu>
      <DropdownMenuTrigger className={style}>{row}</DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-56">
        <DropdownMenuLabel>{label}</DropdownMenuLabel>
        {types.map((type) => (
          <DropdownMenuItem key={type.id} asChild>
            <Link to={target(type)}>{type.name}</Link>
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/** Every stage as a share of the site's content, largest first. */
function StageBreakdown({
  segments,
  types,
}: {
  segments: DonutSegment[];
  types: ContentType[];
}) {
  const { t } = useTranslation('dashboard');
  const [active, setActive] = useState<string>();
  const total = segments.reduce((sum, s) => sum + s.value, 0);
  const sorted = [...segments].sort((a, b) => b.value - a.value);
  return (
    <div className="@container w-full">
      <div className="flex flex-col items-center gap-4 @[25rem]:flex-row @[25rem]:gap-6">
        <StatusDonut
          className="@[25rem]:size-44 @[27rem]:size-48 @[29rem]:size-56"
          segments={sorted}
          total={total}
          label={t('byStatus.total', { count: total })}
          active={active}
          onActive={setActive}
        />
        <div className="w-full min-w-0">
          {sorted.map((segment) => (
            <div
              key={segment.stage}
              onPointerEnter={() => setActive(segment.stage)}
              onPointerLeave={() => setActive(undefined)}
              onFocus={() => setActive(segment.stage)}
              onBlur={() => setActive(undefined)}
              className={cn(
                'rounded-lg',
                active === segment.stage && 'bg-muted',
              )}
            >
              <StageLink segment={segment} total={total} types={types} />
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}

function UpdateNotice() {
  const { t } = useTranslation('dashboard');
  const version = useAvailableUpdate();
  if (!version) return null;
  return (
    <Notice tone="info" className="items-center [&>svg]:mt-0">
      <DownloadSimple />
      <p className="min-w-0 flex-1">{t('update.available', { version })}</p>
      <Button asChild size="sm" variant="outline">
        <Link to="/settings/updates">{t('update.view')}</Link>
      </Button>
    </Notice>
  );
}

export function Dashboard() {
  // The activity list reads its events from the audit catalog.
  const { t } = useTranslation(['dashboard', 'audit']);
  const { user } = useAuth();
  const {
    siteId,
    site: selectedSite,
    sites,
    isLoading: sitesLoading,
  } = useSelectedSite();
  const { data: contentTypes = [], isLoading: contentTypesLoading } =
    useContentTypes(siteId);

  const {
    data: dashboard,
    isLoading: recentLoading,
    isError: summaryError,
    refetch,
  } = useQuery({
    queryKey: queryKeys.contentDashboard(siteId),
    queryFn: ({ signal }) =>
      api.get<ContentDashboard>(adminUrl(siteId, '/dashboard'), { signal }),
    enabled:
      Boolean(siteId) &&
      Boolean(selectedSite) &&
      hasAnyPermission(selectedSite, 'content:view'),
    staleTime: 30_000,
  });
  const totalContent = dashboard?.total ?? 0;
  const publishedCount = dashboard?.stage_counts.published ?? 0;
  const draftCount = dashboard?.stage_counts.draft ?? 0;
  const attachType = (entries: ContentEntry[]): RecentEntry[] =>
    entries.flatMap((entry) => {
      const contentType = contentTypes.find(
        (type) => type.id === entry.content_type_id,
      );
      return contentType ? [{ ...entry, contentType }] : [];
    });
  const recent = attachType(dashboard?.recent ?? []);
  const summaryLoading = recentLoading || contentTypesLoading;
  const share = (count: number) =>
    totalContent > 0 ? count / totalContent : 0;
  const mine = attachType(dashboard?.my_recent ?? []);

  const { data: assetData } = useAssets({ siteId, limit: 1 });
  const canViewAudit = hasAnyPermission(
    selectedSite,
    'audit:view_own',
    'audit:view_all',
  );
  const audit = useAuditLogs(
    {
      siteId,
      limit: ACTIVITY_LIMIT,
    },
    { enabled: Boolean(selectedSite) && canViewAudit },
  );

  if (sitesLoading) {
    return (
      <div className="space-y-6">
        <Skeleton className="h-10 w-64" />
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-5">
          {Array.from({ length: 5 }).map((_, i) => (
            <Skeleton key={i} className="h-20 w-full rounded-xl" />
          ))}
        </div>
        <Skeleton className="h-96 w-full rounded-xl" />
      </div>
    );
  }

  if (sites.length === 0) {
    return (
      <div className="flex min-h-[60vh] items-center justify-center">
        <EmptyState className="w-full max-w-xl">
          <EmptyStateIcon>
            <Globe />
          </EmptyStateIcon>
          <EmptyStateTitle role="heading" aria-level={1}>
            {t('noSites.title')}
          </EmptyStateTitle>
          <EmptyStateDescription>
            {t('noSites.description')}
          </EmptyStateDescription>
          <Button asChild className="mt-4">
            <Link to="/sites/new">
              <Plus />
              {t('noSites.action')}
            </Link>
          </Button>
        </EmptyState>
      </div>
    );
  }

  const articleType = contentTypes.find((item) => item.key === 'article');
  const firstName = user?.name?.split(' ')[0];

  const counts = dashboard?.stage_counts ?? {};
  const stages = new Set([
    'published',
    'in_review',
    'scheduled',
    'draft',
    ...Object.keys(counts),
  ]);
  const donutSegments = Array.from(stages, (stage) => {
    const { label, chartColor } = contentStagePresentation(stage);
    return { stage, label, value: counts[stage] ?? 0, color: chartColor };
  });

  const activity = audit.isPlaceholderData ? [] : (audit.data?.items ?? []);

  return (
    <Page className="mx-auto max-w-[1280px] space-y-4 lg:space-y-4 [&>header]:mb-7">
      <PageHeader>
        <PageHeading>
          <PageTitle>
            {firstName ? t('welcomeNamed', { name: firstName }) : t('welcome')}
          </PageTitle>
          <PageDescription>{t('intro')}</PageDescription>
        </PageHeading>
        <PageActions>
          <Button asChild>
            <Link
              to={
                articleType
                  ? `/content/${articleType.key}/new`
                  : '/content-types'
              }
            >
              <FilePenLine />
              {articleType ? t('newArticle') : t('createType')}
            </Link>
          </Button>
        </PageActions>
      </PageHeader>

      <UpdateNotice />

      <div className="grid grid-cols-2 gap-3 max-lg:[&>:last-child]:col-span-2 lg:grid-cols-5">
        <StatCard
          icon={<Stack />}
          label={t('stats.total')}
          value={formatCount(totalContent)}
          loading={summaryLoading}
          meter={share(publishedCount)}
          caption={t('stats.captions.total', {
            percent: formatPercent(share(publishedCount)),
          })}
        />
        <StatCard
          icon={<CheckCircle />}
          label={t('stats.published')}
          value={formatCount(publishedCount)}
          loading={summaryLoading}
          meter={share(publishedCount)}
          meterColor="hsl(var(--success-solid))"
          caption={t('stats.captions.ofTotal', {
            total: formatCount(totalContent),
          })}
        />
        <StatCard
          icon={<PencilSimpleLine />}
          label={t('stats.drafts')}
          value={formatCount(draftCount)}
          loading={summaryLoading}
          meter={share(draftCount)}
          meterColor="hsl(var(--chart-4))"
          caption={t('stats.captions.ofTotal', {
            total: formatCount(totalContent),
          })}
        />
        <StatCard
          icon={<SquaresFour />}
          label={t('stats.contentTypes')}
          value={formatCount(contentTypes.length)}
          loading={contentTypesLoading}
          caption={t('stats.captions.contentTypes')}
        />
        <StatCard
          icon={<ImageSquare />}
          label={t('stats.assets')}
          value={formatCount(assetData?.total ?? 0)}
          caption={t('stats.captions.assets')}
        />
      </div>

      <div className="grid gap-4 xl:grid-cols-[minmax(360px,1.25fr)_minmax(0,1.75fr)]">
        <Card>
          <CardHeader>
            <CardHeading
              title={t('byStatus.title')}
              description={t('byStatus.description')}
            />
          </CardHeader>
          <CardContent className="flex items-center">
            {recentLoading || contentTypesLoading ? (
              <Skeleton className="h-64 w-full" />
            ) : summaryError ? (
              <Button variant="outline" onClick={() => void refetch()}>
                {t('retry')}
              </Button>
            ) : (
              <StageBreakdown segments={donutSegments} types={contentTypes} />
            )}
          </CardContent>
        </Card>

        <Card>
          <CardHeader>
            <CardHeading
              title={t('mine.title')}
              description={t('mine.description')}
            />
          </CardHeader>
          <CardContent>
            {recentLoading || contentTypesLoading ? (
              <div className="space-y-2">
                {Array.from({ length: 3 }).map((_, i) => (
                  <Skeleton key={i} className="h-12 w-full rounded-lg" />
                ))}
              </div>
            ) : summaryError ? (
              <Button variant="outline" onClick={() => void refetch()}>
                {t('retry')}
              </Button>
            ) : mine.length === 0 ? (
              <p className="py-2 text-sm text-muted-foreground">
                <Trans
                  t={t}
                  i18nKey="mine.empty"
                  components={{
                    anchor: (
                      <Link
                        to={
                          articleType
                            ? `/content/${articleType.key}/new`
                            : '/content-types'
                        }
                        className="text-foreground underline-offset-4 hover:underline"
                      />
                    ),
                  }}
                />
              </p>
            ) : (
              <div className="-my-1 flex flex-col">
                {mine.map((entry) => (
                  <EntryRow key={entry.id} entry={entry} />
                ))}
              </div>
            )}
          </CardContent>
        </Card>
      </div>

      {canViewAudit && (
        <Card>
          <CardHeader>
            <CardHeading
              title={t('activity.title')}
              description={t('activity.description')}
            />
            <CardAction>
              <Button asChild size="sm" variant="outline">
                <Link to="/audit">
                  <span>{t('activity.viewAll')}</span>
                  <CaretRight className="h-4 w-4" />
                </Link>
              </Button>
            </CardAction>
          </CardHeader>
          <CardContent>
            {audit.isPending || audit.isPlaceholderData ? (
              <Skeleton className="h-40" />
            ) : audit.isError ? (
              <Button variant="outline" onClick={() => void audit.refetch()}>
                {t('retry')}
              </Button>
            ) : activity.length > 0 ? (
              <ul className="-my-1 divide-y divide-border/40">
                {activity.map((log) => (
                  <ActivityRow key={log.id} log={log} types={contentTypes} />
                ))}
              </ul>
            ) : recent.length > 0 ? (
              // Fall back to recently updated entries when no activity has been
              // recorded for this user and site.
              <div className="-my-1 flex flex-col">
                {recent.slice(0, ACTIVITY_LIMIT).map((entry) => (
                  <EntryRow key={entry.id} entry={entry} />
                ))}
              </div>
            ) : (
              <p className="py-2 text-sm text-muted-foreground">
                {t('activity.empty')}
              </p>
            )}
          </CardContent>
        </Card>
      )}
    </Page>
  );
}
