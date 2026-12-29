import { PlugsConnected, ShieldCheck } from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { RunnerWarning } from '@/components/plugins/RunnerWarning';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { Button } from '@/components/ui/button';
import { CopyField } from '@/components/ui/copy-field';
import { Notice } from '@/components/ui/notice';
import {
  usePluginRunnerStatus,
  useSetPluginServices,
} from '@/hooks/usePlugins';
import { formatList } from '@/lib/format';
import { errorMessage } from '@/lib/utils';

/** A runner that was just turned on needs a moment to connect. */
const STARTUP_MS = 60_000;

/**
 * Whether sidecar plugins can run here and are isolated. Where the services
 * that run them are optional, it also turns them on and off.
 */
export function PluginRunnerNotice({
  activePlugins,
}: {
  /** Names of the sidecars that would stop without the services. */
  activePlugins: string[];
}) {
  const { t } = useTranslation(['plugins', 'common']);
  const { data: status, dataUpdatedAt } = usePluginRunnerStatus();
  const setServices = useSetPluginServices();
  const [confirmingOff, setConfirmingOff] = useState(false);
  if (!status) return null;

  const { services } = status;
  const change = (enabled: boolean) =>
    setServices.mutate(enabled, {
      onError: (error: Error) => toast.error(errorMessage(error)),
    });

  if (services && !services.enabled) {
    return (
      <Notice className="items-center [&>svg]:mt-0">
        <PlugsConnected />
        <p className="min-w-0 flex-1">
          {services.command ? t('runner.offCommand') : t('runner.off')}
        </p>
        {services.command ? (
          <CopyField value={services.command} label={t('runner.copyCommand')} />
        ) : (
          <Button
            size="sm"
            onClick={() => change(true)}
            disabled={setServices.isPending}
          >
            {setServices.isPending ? t('runner.turningOn') : t('runner.turnOn')}
          </Button>
        )}
      </Notice>
    );
  }

  const turnOff = services && !services.command && (
    <Button
      variant="outline"
      size="sm"
      onClick={() =>
        activePlugins.length > 0 ? setConfirmingOff(true) : change(false)
      }
      disabled={setServices.isPending}
    >
      {setServices.isPending ? t('runner.turningOff') : t('runner.turnOff')}
    </Button>
  );
  const starting =
    services?.enabled &&
    !status.online &&
    setServices.variables === true &&
    dataUpdatedAt - setServices.submittedAt < STARTUP_MS;
  const runners = status.runners ?? [];
  const warnings = status.warnings ?? [];

  return (
    <>
      {starting || warnings.length === 0 ? (
        <div className="flex items-center justify-between gap-4">
          <p className="flex items-center gap-2 text-xs text-muted-foreground">
            <ShieldCheck className="size-4 shrink-0" />
            {starting
              ? t('runner.starting')
              : runners.length === 1
                ? t('runner.oneOnline', { name: runners[0].name })
                : t('runner.manyOnline', { count: runners.length })}
          </p>
          {turnOff}
        </div>
      ) : (
        <RunnerWarning warnings={warnings} action={turnOff} />
      )}

      <AlertDialog open={confirmingOff} onOpenChange={setConfirmingOff}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('runner.turnOffTitle')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('runner.turnOffDescription', {
                count: activePlugins.length,
                names: formatList(activePlugins),
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common:actions.cancel')}</AlertDialogCancel>
            <AlertDialogAction onClick={() => change(false)}>
              {t('runner.turnOff')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
