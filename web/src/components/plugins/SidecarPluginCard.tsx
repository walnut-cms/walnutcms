import { CaretDown, ShieldCheck, Trash } from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent } from '@/components/ui/card';
import { Notice } from '@/components/ui/notice';
import { Progress } from '@/components/ui/progress';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import {
  isActiveJob,
  isSidecarBusy,
  useCancelPluginJob,
  usePluginJobs,
} from '@/hooks/usePlugins';
import { i18n } from '@/i18n';
import type { PluginJob, PluginSummary } from '@/lib/api';
import { formatRelativeTime } from '@/lib/format';
import { cn, errorMessage } from '@/lib/utils';
import { getStatusTone, PluginFailureNotice, PluginIcon } from './PluginStatus';
import { SidecarRunHistory } from './SidecarRunHistory';

const JOB_STATUS_BADGE: Record<
  PluginJob['status'],
  {
    label: string;
    tone: 'neutral' | 'info' | 'success' | 'danger';
  }
> = {
  pending: {
    get label() {
      return i18n.t('plugins:jobStatus.pending');
    },
    tone: 'neutral',
  },
  running: {
    get label() {
      return i18n.t('plugins:jobStatus.running');
    },
    tone: 'info',
  },
  completed: {
    get label() {
      return i18n.t('plugins:jobStatus.completed');
    },
    tone: 'success',
  },
  failed: {
    get label() {
      return i18n.t('plugins:jobStatus.failed');
    },
    tone: 'danger',
  },
  canceled: {
    get label() {
      return i18n.t('plugins:jobStatus.canceled');
    },
    tone: 'neutral',
  },
};

/** When the sidecar last did something, from its current or latest run. */
function lastActivity(plugin: PluginSummary): string | null {
  const active = plugin.active_run;
  if (active) {
    return i18n.t('plugins:sidecar.runStarted', {
      time: formatRelativeTime(active.started_at ?? active.created_at),
    });
  }
  const last = plugin.last_run;
  if (last) {
    return i18n.t('plugins:sidecar.lastRun', {
      time: formatRelativeTime(last.finished_at ?? last.created_at),
    });
  }
  return null;
}

function SidecarProgress({ plugin }: { plugin: PluginSummary }) {
  const { t } = useTranslation('plugins');
  const payload = plugin.status_payload ?? {};
  const done = Number(payload.done ?? 0);
  const total = Number(payload.total ?? 0);
  const failed = Number(payload.failed ?? 0);
  const phase = typeof payload.phase === 'string' ? payload.phase : '';
  const message = typeof payload.message === 'string' ? payload.message : '';

  if (!phase && total === 0) {
    return null;
  }

  const percent =
    total > 0 ? Math.min(100, Math.round((done / total) * 100)) : 0;

  return (
    <div className="space-y-2">
      <div className="flex items-center justify-between text-xs text-muted-foreground">
        <span>
          {phase ? t('sidecar.phase', { phase }) : t('sidecar.progress')}
        </span>
        <span>
          {total > 0
            ? t('sidecar.progressOf', { done, total, percent })
            : t('sidecar.progressDone', { count: done })}
          {failed > 0 && (
            <span className="text-destructive ml-2">
              {t('sidecar.progressFailed', { count: failed })}
            </span>
          )}
        </span>
      </div>
      {total > 0 && <Progress value={percent} />}
      {message && <p className="text-xs text-muted-foreground">{message}</p>}
    </div>
  );
}

function SidecarImportPanel({
  plugin,
  onStartImport,
}: {
  plugin: PluginSummary;
  onStartImport: () => void;
}) {
  const { t } = useTranslation(['plugins', 'common']);
  const { data: jobs = [] } = usePluginJobs(plugin.id);
  const cancelJob = useCancelPluginJob(plugin.id);

  const latest = jobs[0];
  const hasActiveJob = !!latest && isActiveJob(latest);
  const ready = plugin.enabled && plugin.approval_state === 'approved';

  return (
    <div className="rounded-xl border border-border/50 bg-muted/10 px-4 py-3 space-y-2">
      <div className="flex items-center justify-between gap-3">
        <div className="min-w-0">
          <p className="text-sm font-medium">
            {plugin.import_job?.title ?? t('sidecar.contentImport')}
          </p>
          <p className="text-xs text-muted-foreground">
            {ready
              ? plugin.import_job?.description
              : plugin.approval_state === 'pending'
                ? t('sidecar.approveToImport')
                : t('sidecar.enableToImport')}
          </p>
        </div>
        <Button
          size="sm"
          variant="outline"
          onClick={onStartImport}
          disabled={!ready || hasActiveJob}
        >
          {t('sidecar.newImport')}
        </Button>
      </div>

      {latest && (
        <div className="flex items-center gap-2 text-xs text-muted-foreground">
          <StatusBadge tone={JOB_STATUS_BADGE[latest.status].tone}>
            {JOB_STATUS_BADGE[latest.status].label}
          </StatusBadge>
          <span className="truncate">
            {latest.file_name}
            {latest.message ? ` — ${latest.message}` : ''}
            {/* attempts counts runs started for the job, so the first run is 1. */}
            {latest.status === 'pending' && latest.attempts > 1
              ? ` — ${t('sidecar.retrying', { attempt: latest.attempts })}`
              : ''}
          </span>
          {isActiveJob(latest) && (
            <Button
              size="sm"
              variant="ghost"
              className="h-6 px-2 text-xs"
              onClick={() =>
                cancelJob.mutate(latest.id, {
                  onSuccess: () => toast.success(t('sidecar.importCanceled')),
                  onError: (error: Error) => toast.error(errorMessage(error)),
                })
              }
              disabled={cancelJob.isPending}
            >
              {t('common:actions.cancel')}
            </Button>
          )}
        </div>
      )}
    </div>
  );
}

export function SidecarPluginCard({
  plugin,
  onToggleEnabled,
  toggling,
  onUninstall,
  onStartImport,
  onReviewPermissions,
}: {
  plugin: PluginSummary;
  onToggleEnabled: (enabled: boolean) => void;
  toggling: boolean;
  onUninstall: () => void;
  onStartImport: () => void;
  onReviewPermissions: () => void;
}) {
  const { t } = useTranslation('plugins');
  const [showRuns, setShowRuns] = useState(false);
  const tone = getStatusTone(plugin);
  const pending = plugin.approval_state === 'pending';
  const activity = lastActivity(plugin);

  return (
    <Card className="group border-border/50 transition-[border-color] hover:border-border">
      <CardContent className="space-y-3 px-5 py-4 transition-colors group-hover:bg-muted/10">
        <div className="flex items-center gap-4">
          <div className="h-10 w-10 rounded-xl bg-background flex items-center justify-center border border-border/50 shrink-0">
            <PluginIcon plugin={plugin} />
          </div>
          <div className="flex-1 min-w-0">
            <div className="flex items-center gap-2">
              <p className="font-medium">{plugin.name}</p>
              {plugin.managed && <Badge>{t('sidecar.managed')}</Badge>}
              {plugin.site_id && (
                <Badge variant="outline">{plugin.site_id}</Badge>
              )}
            </div>
            <p className="text-sm text-muted-foreground truncate">
              {plugin.description || plugin.id}
            </p>
          </div>
          <div className="flex items-center gap-2 shrink-0">
            {activity && (
              <span className="text-xs text-muted-foreground hidden sm:inline">
                {activity}
              </span>
            )}
            <StatusBadge tone={tone.tone}>{tone.label}</StatusBadge>
            {pending ? (
              <Button size="sm" onClick={onReviewPermissions}>
                {t('permissions.reviewTitle')}
              </Button>
            ) : (
              <>
                <Button
                  variant="ghost"
                  size="icon-sm"
                  title={t('permissions.title')}
                  onClick={onReviewPermissions}
                >
                  <ShieldCheck className="h-4 w-4" />
                </Button>
                <Switch
                  id={`sidecar-toggle-${plugin.id}`}
                  aria-label={t('sidecar.enableName', { name: plugin.name })}
                  checked={plugin.enabled}
                  onCheckedChange={onToggleEnabled}
                  disabled={toggling}
                />
              </>
            )}
            <Button
              variant="ghost"
              size="icon-sm"
              title={t('sidecar.uninstall')}
              onClick={onUninstall}
            >
              <Trash className="h-4 w-4 text-destructive" />
            </Button>
          </div>
        </div>

        {pending && (
          <Notice tone="warning">
            <p>{t('sidecar.needsApproval')}</p>
          </Notice>
        )}

        <PluginFailureNotice plugin={plugin} className="py-2.5" />

        <SidecarProgress plugin={plugin} />

        {plugin.import_job && (
          <SidecarImportPanel plugin={plugin} onStartImport={onStartImport} />
        )}

        {(plugin.last_run || plugin.active_run) && (
          <div className="space-y-2">
            <button
              type="button"
              className="flex items-center gap-1 text-xs font-medium text-muted-foreground hover:text-foreground"
              aria-expanded={showRuns}
              onClick={() => setShowRuns((open) => !open)}
            >
              <CaretDown
                className={cn(
                  'size-3 transition-transform',
                  !showRuns && '-rotate-90',
                )}
              />
              {t('sidecar.runHistory')}
            </button>
            {showRuns && (
              <SidecarRunHistory
                pluginId={plugin.id}
                busy={isSidecarBusy(plugin)}
              />
            )}
          </div>
        )}
      </CardContent>
    </Card>
  );
}
