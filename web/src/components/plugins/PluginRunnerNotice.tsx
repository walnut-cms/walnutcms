import { ShieldCheck, ShieldWarning } from '@phosphor-icons/react';
import { useTranslation } from 'react-i18next';
import { Notice } from '@/components/ui/notice';
import { usePluginRunnerStatus } from '@/hooks/usePlugins';

/** Warnings that mean sidecars cannot run at all, not just weaker isolation. */
const BLOCKING_CODES = new Set([
  'runner_disabled',
  'runner_secret_missing',
  'runner_offline',
]);

/**
 * Where sidecar plugins run and anything the current setup cannot enforce,
 * so an admin approving a plugin knows what the sandbox really guarantees.
 */
export function PluginRunnerNotice() {
  const { t } = useTranslation('plugins');
  const { data: status } = usePluginRunnerStatus();
  if (!status) return null;

  const warnings = status.warnings ?? [];
  if (warnings.length === 0) {
    const runners = status.runners ?? [];
    return (
      <p className="flex items-center gap-2 text-xs text-muted-foreground">
        <ShieldCheck className="size-4 shrink-0" />
        {runners.length === 1
          ? t('runner.oneOnline', { name: runners[0].name })
          : t('runner.manyOnline', { count: runners.length })}
      </p>
    );
  }

  const blocking = warnings.some((warning) => BLOCKING_CODES.has(warning.code));
  return (
    <Notice tone={blocking ? 'danger' : 'warning'}>
      <ShieldWarning />
      <div className="space-y-1">
        <p className="font-medium">
          {blocking ? t('runner.blocked') : t('runner.reduced')}
        </p>
        <ul className="space-y-1">
          {warnings.map((warning) => (
            <li key={warning.code}>{warning.message}</li>
          ))}
        </ul>
      </div>
    </Notice>
  );
}
