import {
  CheckCircle,
  CircleNotch,
  Database,
  EnvelopeSimple,
  Plugs,
  PlugsConnected,
  SealWarning,
  ShieldWarning,
  WarningCircle,
} from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { i18n } from '@/i18n';
import type { PluginDetail, PluginSummary } from '@/lib/api';
import { formatTime } from '@/lib/format';
import { cn } from '@/lib/utils';

export function getStatusTone(plugin: PluginSummary) {
  if (plugin.kind === 'sidecar') {
    return getSidecarStatusTone(plugin);
  }

  if (!plugin.enabled) {
    return {
      label: i18n.t('plugins:status.disabled'),
      tone: 'neutral' as const,
      icon: PlugsConnected,
    };
  }

  if (
    plugin.health_status === 'healthy' &&
    plugin.runtime_state === 'running'
  ) {
    return {
      label: i18n.t('plugins:status.healthy'),
      tone: 'success' as const,
      icon: CheckCircle,
    };
  }

  return {
    label: i18n.t('plugins:status.needsAttention'),
    tone: 'danger' as const,
    icon: WarningCircle,
  };
}

/** A sidecar runs on a plugin runner: a job plugin is idle between imports,
 * so "stopped" is its normal resting state rather than a fault. */
function getSidecarStatusTone(plugin: PluginSummary) {
  if (plugin.approval_state === 'pending') {
    return {
      label: i18n.t('plugins:status.needsApproval'),
      tone: 'warning' as const,
      icon: ShieldWarning,
    };
  }
  if (!plugin.enabled) {
    return {
      label: i18n.t('plugins:status.disabled'),
      tone: 'neutral' as const,
      icon: PlugsConnected,
    };
  }
  if (plugin.runtime_state === 'failed') {
    return {
      label: i18n.t('plugins:status.needsAttention'),
      tone: 'danger' as const,
      icon: WarningCircle,
    };
  }
  const run = plugin.active_run;
  if (run?.status === 'running') {
    return {
      label: i18n.t('plugins:status.running'),
      tone: 'success' as const,
      icon: CheckCircle,
    };
  }
  if (run?.status === 'stopping') {
    return {
      label: i18n.t('plugins:status.stopping'),
      tone: 'info' as const,
      icon: CircleNotch,
    };
  }
  if (run || plugin.lifecycle === 'service') {
    return {
      label: i18n.t('plugins:status.starting'),
      tone: 'info' as const,
      icon: CircleNotch,
    };
  }
  if (plugin.has_active_job) {
    // A job waits for a runner to start a run for it.
    return {
      label: i18n.t('plugins:status.queued'),
      tone: 'info' as const,
      icon: CircleNotch,
    };
  }
  return {
    label: i18n.t('plugins:status.ready'),
    tone: 'success' as const,
    icon: CheckCircle,
  };
}

// Enabling or configuring a plugin records desired state: the API returns
// 200 with the converged detail even when the runtime failed to start.
export function notifyPluginStateSaved(
  detail: PluginDetail,
  successMessage: string,
) {
  if (detail.enabled && detail.runtime_state === 'failed') {
    toast.warning(
      i18n.t('plugins:status.failedToStart', { name: detail.name }),
      {
        description: detail.last_error || i18n.t('plugins:status.checkConfig'),
      },
    );
    return;
  }
  toast.success(successMessage);
}

export function PluginIcon({ plugin }: { plugin: PluginSummary }) {
  if (plugin.id === 'email.aws_ses') {
    return <EnvelopeSimple className="size-4" />;
  }
  if (plugin.id === 'backup.object_storage') {
    return <Database className="size-4" />;
  }
  return <Plugs className="size-4" />;
}

export function PluginFailureNotice({
  plugin,
  className,
}: {
  plugin: PluginSummary;
  className?: string;
}) {
  const { t } = useTranslation('plugins');
  return (
    <>
      {plugin.last_error && (
        <div
          className={cn(
            'flex items-start gap-2 rounded-xl border border-destructive-solid/30 bg-destructive-solid/5 px-4 py-3',
            className,
          )}
        >
          <SealWarning className="h-4 w-4 text-destructive mt-0.5 shrink-0" />
          <p className="text-sm text-destructive">{plugin.last_error}</p>
        </div>
      )}
      {plugin.consecutive_failures > 0 && (
        <p className="text-xs text-muted-foreground">
          {t('status.failures', { count: plugin.consecutive_failures })}
          {plugin.next_retry_at
            ? ` · ${t('status.nextRetry', { time: formatTime(plugin.next_retry_at) })}`
            : ''}
        </p>
      )}
    </>
  );
}
