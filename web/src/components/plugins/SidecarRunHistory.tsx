import { useTranslation } from 'react-i18next';
import { StatusBadge } from '@/components/ui/status-badge';
import { usePluginRuns } from '@/hooks/usePlugins';
import { i18n } from '@/i18n';
import type { PluginRunSummary } from '@/lib/api';
import { formatDateTime } from '@/lib/format';

const RUN_STATUS_BADGE: Record<
  PluginRunSummary['status'],
  { label: string; tone: 'neutral' | 'info' | 'success' | 'danger' }
> = {
  assigned: {
    get label() {
      return i18n.t('plugins:runStatus.assigned');
    },
    tone: 'info',
  },
  running: {
    get label() {
      return i18n.t('plugins:runStatus.running');
    },
    tone: 'info',
  },
  stopping: {
    get label() {
      return i18n.t('plugins:runStatus.stopping');
    },
    tone: 'info',
  },
  succeeded: {
    get label() {
      return i18n.t('plugins:runStatus.succeeded');
    },
    tone: 'success',
  },
  failed: {
    get label() {
      return i18n.t('plugins:runStatus.failed');
    },
    tone: 'danger',
  },
  stopped: {
    get label() {
      return i18n.t('plugins:runStatus.stopped');
    },
    tone: 'neutral',
  },
  lost: {
    get label() {
      return i18n.t('plugins:runStatus.lost');
    },
    tone: 'danger',
  },
};

function formatDuration(run: PluginRunSummary): string | null {
  if (!run.started_at) return null;
  const end = run.finished_at ? new Date(run.finished_at) : new Date();
  const seconds = Math.max(
    0,
    Math.round((end.getTime() - new Date(run.started_at).getTime()) / 1000),
  );
  if (seconds < 60) return `${seconds}s`;
  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ${seconds % 60}s`;
  return `${Math.floor(minutes / 60)}h ${minutes % 60}m`;
}

function RunRow({ run }: { run: PluginRunSummary }) {
  const badge = RUN_STATUS_BADGE[run.status];
  const duration = formatDuration(run);
  const details = [
    formatDateTime(run.started_at ?? run.created_at),
    duration,
    run.exit_code != null
      ? i18n.t('plugins:sidecar.exitCode', { code: run.exit_code })
      : null,
  ].filter(Boolean);

  return (
    <li className="space-y-1.5 py-2.5">
      <div className="flex items-center gap-2 text-xs text-muted-foreground">
        <StatusBadge tone={badge.tone}>{badge.label}</StatusBadge>
        <span className="truncate">{details.join(' · ')}</span>
      </div>
      {run.error && <p className="text-xs text-destructive">{run.error}</p>}
      {run.log_tail && (
        <details>
          <summary className="cursor-pointer text-xs font-medium">
            {i18n.t('plugins:sidecar.output')}
          </summary>
          <pre className="mt-2 max-h-48 overflow-auto whitespace-pre-wrap break-all rounded-sm bg-muted p-2 text-xs">
            {run.log_tail}
          </pre>
        </details>
      )}
    </li>
  );
}

export function SidecarRunHistory({
  pluginId,
  busy,
}: {
  pluginId: string;
  /** A run is expected soon; keep the list fresh until it shows up. */
  busy: boolean;
}) {
  const { t } = useTranslation('plugins');
  const { data: runs = [], isLoading } = usePluginRuns(pluginId, busy);
  if (isLoading) {
    return (
      <p className="text-xs text-muted-foreground">
        {t('sidecar.loadingRuns')}
      </p>
    );
  }
  if (runs.length === 0) {
    return (
      <p className="text-xs text-muted-foreground">{t('sidecar.noRuns')}</p>
    );
  }
  return (
    <ul className="divide-y divide-border/60">
      {runs.map((run) => (
        <RunRow key={run.id} run={run} />
      ))}
    </ul>
  );
}
