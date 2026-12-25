import { Database } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Link } from 'react-router';
import { Button } from '@/components/ui/button';
import type { PluginDetail } from '@/lib/api';
import { formatDateTime } from '@/lib/format';
import { cn } from '@/lib/utils';

function SummaryTile({
  label,
  value,
  className,
}: {
  label: string;
  value: string;
  className?: string;
}) {
  return (
    <div className="rounded-xl border border-border/60 bg-background px-4 py-3">
      <p className="text-xs text-muted-foreground">{label}</p>
      <p className={cn('mt-1 text-sm font-medium', className)}>{value}</p>
    </div>
  );
}

export function BackupPluginSummary({
  detail,
}: {
  detail: PluginDetail | null;
}) {
  const { t } = useTranslation('plugins');
  const config = detail?.global_config ?? {};
  const nextScheduledAt = config.next_scheduled_at
    ? String(config.next_scheduled_at)
    : undefined;

  return (
    <div className="space-y-4">
      <div>
        <h3 className="text-sm font-medium mb-4 flex items-center gap-2">
          <Database className="h-4 w-4 text-muted-foreground" />
          {t('backup.summary')}
        </h3>
        <div className="grid gap-3 sm:grid-cols-2">
          <SummaryTile
            label={t('backup.provider')}
            value={String(config.provider ?? '—')}
          />
          <SummaryTile
            label={t('backup.bucket')}
            value={String(config.bucket ?? '—')}
          />
          <SummaryTile
            label={t('backup.prefix')}
            value={String(config.prefix ?? '—')}
          />
          <SummaryTile
            label={t('backup.nextRun')}
            value={formatDateTime(nextScheduledAt)}
          />
        </div>
      </div>

      <div className="flex items-center justify-between rounded-xl border border-border/60 px-4 py-3">
        <div>
          <p className="text-sm font-medium">{t('backup.settingsTitle')}</p>
          <p className="text-xs text-muted-foreground">
            {t('backup.settingsHint')}
          </p>
        </div>
        <Button variant="outline" asChild>
          <Link to="/settings/backups">{t('backup.openSettings')}</Link>
        </Button>
      </div>
    </div>
  );
}
