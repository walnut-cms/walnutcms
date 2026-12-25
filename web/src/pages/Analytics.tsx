import {
  ArrowClockwise,
  ChartBar,
  CheckCircle,
  Lightning,
  Textbox,
  WarningCircle,
  WebhooksLogo,
} from '@phosphor-icons/react';
import { useId, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { BarList } from '@/components/charts/bar-list';
import {
  type ChartSeries,
  ColumnChart,
} from '@/components/charts/column-chart';
import { ChartLegend } from '@/components/charts/legend';
import { Meter, RingMeter } from '@/components/charts/meter';
import { formatShare } from '@/components/charts/scale';
import { SegmentedBar } from '@/components/charts/segmented-bar';
import { Sparkline } from '@/components/charts/sparkline';
import { Button } from '@/components/ui/button';
import {
  Card,
  CardAction,
  CardContent,
  CardHeader,
  CardHeading,
} from '@/components/ui/card';
import { Notice } from '@/components/ui/notice';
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
import { StatCard } from '@/components/ui/stat-card';
import { useSiteAnalytics } from '@/hooks/useAnalytics';
import { useSelectedSite } from '@/hooks/useSites';
import { i18n } from '@/i18n';
import {
  type AnalyticsRange,
  type APIUsageBreakdown,
  type DailyCount,
  hasPermission,
} from '@/lib/api';
import { formatBytes, formatCount, formatPercent } from '@/lib/format';
import { cn } from '@/lib/utils';

const RANGES: AnalyticsRange[] = [7, 30, 90];

/**
 * Each measure keeps one colour across the page, so a tile's sparkline and its
 * full chart read as the same thing: lavender for API traffic, teal for content,
 * peach for forms and pink for assets. Errors use the danger colour.
 */
const COLOR = {
  api: 'var(--color-chart-1)',
  forms: 'var(--color-chart-2)',
  content: 'var(--color-chart-3)',
  assets: 'var(--color-chart-5)',
  errors: 'var(--color-destructive-solid)',
  success: 'var(--color-success-solid)',
} as const;

const PROTOCOL_COLORS: Record<string, string> = {
  rest: 'var(--color-chart-1)',
  graphql: 'var(--color-chart-4)',
};

const API_SERIES: ChartSeries[] = [
  {
    key: 'ok',
    get label() {
      return i18n.t('dashboard:analytics.successful');
    },
    color: COLOR.api,
  },
  {
    key: 'errors',
    get label() {
      return i18n.t('dashboard:analytics.errors');
    },
    color: COLOR.errors,
  },
];

function dailySeries(days: DailyCount[] | undefined) {
  return (days ?? []).map((day) => ({
    date: day.date,
    values: { count: day.count },
  }));
}

function toBarItems(items: APIUsageBreakdown[] | undefined) {
  return (items ?? []).map((item) => ({
    key: item.key,
    label: item.label,
    value: item.requests,
  }));
}

function Metric({
  label,
  value,
  meter,
  loading,
}: {
  label: string;
  value: string;
  meter?: { value: number; color: string };
  loading?: boolean;
}) {
  return (
    <div className="min-w-0">
      <dt className="text-[13px] text-muted-foreground">{label}</dt>
      <dd className="mt-1 space-y-2">
        <div className="text-lg font-medium tracking-[-0.01em]">
          {loading ? <Skeleton className="h-6 w-16" /> : value}
        </div>
        {meter && !loading && <Meter value={meter.value} color={meter.color} />}
      </dd>
    </div>
  );
}

function ActivityCard({
  title,
  description,
  unit,
  color,
  days,
  loading,
}: {
  title: string;
  description: string;
  unit: string;
  color: string;
  days: DailyCount[] | undefined;
  loading: boolean;
}) {
  const { t } = useTranslation('dashboard');
  return (
    <Card>
      <CardHeader>
        <CardHeading title={title} description={description} />
      </CardHeader>
      <CardContent>
        <ColumnChart
          loading={loading}
          height={128}
          label={t('analytics.perDay', { title })}
          series={[{ key: 'count', label: unit, color }]}
          data={dailySeries(days)}
        />
      </CardContent>
    </Card>
  );
}

export function Analytics() {
  const { t } = useTranslation(['dashboard', 'common']);
  const webhookHeadingId = useId();
  const { siteId, site: selectedSite } = useSelectedSite();
  const canView = hasPermission(selectedSite, 'analytics:view');
  const [range, setRange] = useState<AnalyticsRange>(30);
  const { data, isError, isFetching, isLoading, isPlaceholderData, refetch } =
    useSiteAnalytics(siteId, range, {
      enabled: Boolean(selectedSite) && canView,
    });

  // Decide only once the site has resolved so loading never flashes a denial.
  if (selectedSite && !canView) {
    return (
      <Page>
        <PageHeading>
          <PageTitle>{t('analytics.title')}</PageTitle>
          <PageDescription>{t('analytics.noPermission')}</PageDescription>
        </PageHeading>
      </Page>
    );
  }

  const loading = isLoading || !data;
  const api = data?.api;
  const requests = api?.requests ?? 0;
  const errors = (api?.client_errors ?? 0) + (api?.server_errors ?? 0);
  const rangeLabel = t('analytics.lastDays', { count: range });
  const webhooks = data?.webhooks;
  const hasDeliveries = Boolean(webhooks && webhooks.deliveries_24h > 0);

  return (
    <Page className="mx-auto max-w-[1280px]">
      <PageHeader>
        <PageHeading>
          <PageTitle>{t('analytics.title')}</PageTitle>
          <PageDescription>{t('analytics.description')}</PageDescription>
        </PageHeading>
        <PageActions>
          <Select
            value={String(range)}
            onValueChange={(value) => setRange(Number(value) as AnalyticsRange)}
          >
            <SelectTrigger className="w-40" aria-label={t('analytics.range')}>
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              {RANGES.map((days) => (
                <SelectItem key={days} value={String(days)}>
                  {t('analytics.rangeOption', { count: days })}
                </SelectItem>
              ))}
            </SelectContent>
          </Select>
        </PageActions>
      </PageHeader>

      {isError && !data ? (
        <Notice tone="danger" className="items-center">
          <WarningCircle className="mt-0!" />
          <p className="min-w-0 flex-1 text-foreground">
            {t('analytics.loadFailed')}
          </p>
          <Button
            variant="outline"
            size="sm"
            disabled={isFetching}
            onClick={() => void refetch()}
          >
            <ArrowClockwise
              className={isFetching ? 'animate-spin' : undefined}
            />
            {t('common:actions.retry')}
          </Button>
        </Notice>
      ) : (
        // While another range loads, the previous one stays in place, dimmed.
        <div
          aria-busy={isPlaceholderData}
          className={cn(
            'flex flex-col gap-6 transition-opacity',
            isPlaceholderData && 'opacity-60',
          )}
        >
          <div className="grid grid-cols-2 gap-3 lg:grid-cols-4">
            <StatCard
              icon={<Lightning />}
              label={t('analytics.apiRequests')}
              value={formatCount(requests)}
              loading={loading}
              trend={
                !loading && (
                  <Sparkline
                    color={COLOR.api}
                    values={(api?.daily ?? []).map((day) => day.requests)}
                  />
                )
              }
            />
            <StatCard
              icon={<CheckCircle />}
              label={t('stats.published')}
              value={formatCount(data?.content.published ?? 0)}
              loading={loading}
              trend={
                !loading && (
                  <Sparkline
                    color={COLOR.content}
                    values={(data?.content.published_daily ?? []).map(
                      (day) => day.count,
                    )}
                  />
                )
              }
            />
            <StatCard
              icon={<Textbox />}
              label={t('analytics.formSubmissions')}
              value={formatCount(data?.forms.submissions ?? 0)}
              loading={loading}
              trend={
                !loading && (
                  <Sparkline
                    color={COLOR.forms}
                    values={(data?.forms.daily ?? []).map((day) => day.count)}
                  />
                )
              }
            />
            <StatCard
              icon={<WebhooksLogo />}
              label={t('analytics.webhookSuccess')}
              value={
                webhooks && hasDeliveries
                  ? formatPercent(webhooks.success_rate / 100)
                  : '—'
              }
              loading={loading}
              trend={
                webhooks &&
                hasDeliveries && (
                  <RingMeter
                    value={webhooks.success_rate / 100}
                    color={COLOR.success}
                    restColor={COLOR.errors}
                  />
                )
              }
            />
          </div>

          <Card>
            <CardHeader>
              <CardHeading
                title={t('analytics.publicApi')}
                description={t('analytics.publicApiHint', {
                  range: rangeLabel,
                })}
              />
              <CardAction className="self-center">
                <ChartLegend series={API_SERIES} />
              </CardAction>
            </CardHeader>
            <CardContent className="space-y-6">
              <ColumnChart
                loading={loading}
                height={200}
                label={t('analytics.perDay', {
                  title: t('analytics.publicApi'),
                })}
                totalLabel={t('analytics.requests')}
                series={API_SERIES}
                data={(api?.daily ?? []).map((day) => ({
                  date: day.date,
                  values: {
                    ok: Math.max(0, day.requests - day.errors),
                    errors: day.errors,
                  },
                }))}
              />
              <dl className="grid grid-cols-2 gap-x-6 gap-y-5 sm:grid-cols-4">
                <Metric
                  loading={loading}
                  label={t('analytics.cacheHitRate')}
                  value={formatShare(api?.cache_hits ?? 0, requests)}
                  meter={
                    requests > 0
                      ? {
                          value: (api?.cache_hits ?? 0) / requests,
                          color: COLOR.api,
                        }
                      : undefined
                  }
                />
                <Metric
                  loading={loading}
                  label={t('analytics.avgResponse')}
                  value={
                    requests
                      ? t('analytics.ms', {
                          value: formatCount(api?.avg_duration_ms ?? 0),
                        })
                      : '—'
                  }
                />
                <Metric
                  loading={loading}
                  label={t('analytics.errorsByClass')}
                  value={`${formatCount(api?.client_errors ?? 0)} / ${formatCount(api?.server_errors ?? 0)}`}
                />
                <Metric
                  loading={loading}
                  label={t('analytics.errorRate')}
                  value={formatShare(errors, requests)}
                  meter={
                    requests > 0
                      ? { value: errors / requests, color: COLOR.errors }
                      : undefined
                  }
                />
              </dl>
            </CardContent>
          </Card>

          <div className="grid gap-6 lg:grid-cols-3">
            <Card>
              <CardHeader>
                <CardHeading
                  title={t('analytics.protocols')}
                  description={t('analytics.protocolsHint')}
                />
              </CardHeader>
              <CardContent>
                <SegmentedBar
                  loading={loading}
                  label={t('analytics.byProtocol')}
                  empty={t('analytics.noRequests')}
                  segments={(api?.protocols ?? []).map((item) => ({
                    key: item.key,
                    label: item.label,
                    value: item.requests,
                    color: PROTOCOL_COLORS[item.key] ?? 'var(--color-chart-5)',
                  }))}
                />
              </CardContent>
            </Card>
            <Card>
              <CardHeader>
                <CardHeading
                  title={t('analytics.topTypes')}
                  description={t('analytics.topTypesHint')}
                />
              </CardHeader>
              <CardContent>
                <BarList
                  loading={loading}
                  color={COLOR.content}
                  items={toBarItems(api?.content_types)}
                  empty={t('analytics.noReads')}
                />
              </CardContent>
            </Card>
            <Card>
              <CardHeader>
                <CardHeading
                  title={t('analytics.apiKeys')}
                  description={t('analytics.apiKeysHint')}
                />
              </CardHeader>
              <CardContent>
                <BarList
                  loading={loading}
                  color={COLOR.api}
                  items={toBarItems(api?.api_keys)}
                  empty={t('analytics.noRequests')}
                />
              </CardContent>
            </Card>
          </div>

          <div className="grid gap-6 lg:grid-cols-3">
            <ActivityCard
              loading={loading}
              title={t('analytics.publishing')}
              description={t('analytics.publishingHint', { range: rangeLabel })}
              unit={t('stats.published')}
              color={COLOR.content}
              days={data?.content.published_daily}
            />
            <ActivityCard
              loading={loading}
              title={t('analytics.formSubmissions')}
              description={
                data
                  ? t('analytics.spamExcluded', {
                      count: data.forms.spam,
                      formatted: formatCount(data.forms.spam),
                    })
                  : t('analytics.spamExcludedGeneric')
              }
              unit={t('analytics.submissions')}
              color={COLOR.forms}
              days={data?.forms.daily}
            />
            <ActivityCard
              loading={loading}
              title={t('analytics.assetUploads')}
              description={
                data
                  ? t('analytics.assetsUsing', {
                      count: data.assets.total,
                      formatted: formatCount(data.assets.total),
                      size: formatBytes(data.assets.total_bytes),
                    })
                  : t('analytics.assetsHint')
              }
              unit={t('analytics.uploads')}
              color={COLOR.assets}
              days={data?.assets.daily}
            />
          </div>

          <section className="space-y-3" aria-labelledby={webhookHeadingId}>
            <h2
              id={webhookHeadingId}
              className="text-[15px] font-medium tracking-[-0.01em]"
            >
              {t('analytics.webhooks')}
            </h2>
            <div className="grid gap-4 sm:grid-cols-3">
              <StatCard
                label={t('analytics.activeEndpoints')}
                loading={loading}
                value={formatCount(webhooks?.active_endpoints ?? 0)}
              />
              <StatCard
                label={t('analytics.deliveries')}
                loading={loading}
                value={formatCount(webhooks?.deliveries_24h ?? 0)}
              />
              <StatCard
                label={t('analytics.pending')}
                loading={loading}
                value={formatCount(webhooks?.pending_count ?? 0)}
              />
            </div>
          </section>

          <p className="flex items-center gap-2 text-xs text-muted-foreground">
            <ChartBar className="size-3.5" />
            {t('analytics.footnote', {
              timezone: data?.timezone ?? t('analytics.yourTimezone'),
            })}
          </p>
        </div>
      )}
    </Page>
  );
}
