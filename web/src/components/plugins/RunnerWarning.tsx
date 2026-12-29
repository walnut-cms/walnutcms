import { ShieldWarning } from '@phosphor-icons/react';
import type { ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { Notice } from '@/components/ui/notice';
import type { PluginIsolationNotice } from '@/lib/api';

/** Warnings that mean sidecars cannot run at all, not just weaker isolation. */
const BLOCKING_CODES = new Set([
  'runner_disabled',
  'runner_misconfigured',
  'runner_secret_missing',
  'runner_offline',
]);

/** One line for the admin. The docs explain what each setup can isolate. */
export function RunnerWarning({
  warnings,
  action,
}: {
  warnings: PluginIsolationNotice[];
  action?: ReactNode;
}) {
  const { t } = useTranslation('plugins');
  const blocking = warnings.find((warning) => BLOCKING_CODES.has(warning.code));
  return (
    <Notice
      tone={blocking ? 'danger' : 'warning'}
      className="items-center [&>svg]:mt-0"
    >
      <ShieldWarning />
      <p className="min-w-0 flex-1">
        {blocking?.message ?? t('runner.reduced')}
      </p>
      {action}
    </Notice>
  );
}
