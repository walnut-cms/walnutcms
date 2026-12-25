import { ShieldWarning } from '@phosphor-icons/react';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Label } from '@/components/ui/label';
import { Notice } from '@/components/ui/notice';
import { StatusBadge } from '@/components/ui/status-badge';
import {
  useApproveSidecar,
  usePluginRunnerStatus,
  useRevokeSidecar,
} from '@/hooks/usePlugins';
import { i18n } from '@/i18n';
import type {
  ApiError,
  PluginPermission,
  PluginResources,
  PluginSummary,
} from '@/lib/api';
import { formatDateTime } from '@/lib/format';
import { errorMessage } from '@/lib/utils';

// Labels are `plugins:risk.<level>`.
const RISK_TONE: Record<
  PluginPermission['risk'],
  'neutral' | 'warning' | 'danger'
> = {
  low: 'neutral',
  medium: 'warning',
  high: 'danger',
};

function describeRuntime(
  lifecycle: PluginSummary['lifecycle'],
  resources: PluginResources | null | undefined,
) {
  const t = i18n.getFixedT(null, 'plugins');
  const parts = [
    lifecycle === 'service' ? t('runtime.service') : t('runtime.job'),
  ];
  if (resources?.memory_mb) {
    parts.push(t('runtime.memory', { mb: resources.memory_mb }));
  }
  if (lifecycle !== 'service' && resources?.timeout_minutes) {
    const minutes = resources.timeout_minutes;
    parts.push(
      minutes % 60 === 0
        ? t('runtime.stoppedAfterHours', { count: minutes / 60 })
        : t('runtime.stoppedAfterMinutes', { count: minutes }),
    );
  }
  return parts.join(' · ');
}

function PermissionList({ permissions }: { permissions: PluginPermission[] }) {
  const { t } = useTranslation('plugins');
  if (permissions.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">{t('permissions.none')}</p>
    );
  }
  return (
    <ul className="divide-y divide-border rounded-lg border border-border">
      {permissions.map((permission) => (
        <li key={permission.id} className="space-y-1 px-4 py-3">
          <div className="flex items-center justify-between gap-3">
            <p className="text-sm font-medium">{permission.title}</p>
            <StatusBadge tone={RISK_TONE[permission.risk]}>
              {t(`risk.${permission.risk}`)}
            </StatusBadge>
          </div>
          <p className="text-sm text-muted-foreground">
            {permission.description}
          </p>
          <p className="font-mono text-xs text-muted-foreground">
            {permission.id}
          </p>
        </li>
      ))}
    </ul>
  );
}

/**
 * Reviews a sidecar's permissions. A pending plugin is approved all at once,
 * with the exact list shown here; an approved one can have its grants revoked.
 * Mount it with a `key` per plugin so its choices reset between opens.
 */
export function SidecarPermissionsDialog({
  plugin,
  onClose,
}: {
  plugin: PluginSummary | undefined;
  onClose: () => void;
}) {
  const { t } = useTranslation(['plugins', 'common']);
  const approve = useApproveSidecar();
  const revoke = useRevokeSidecar();
  const { data: runner } = usePluginRunnerStatus();
  const [enable, setEnable] = useState(true);

  const pending = plugin?.approval_state === 'pending';
  const requested = plugin?.requested_permissions ?? [];
  const granted = new Set(plugin?.granted_permissions ?? []);
  const shown = pending
    ? requested
    : requested.filter((permission) => granted.has(permission.id));
  const warnings = runner?.warnings ?? [];

  const submitApproval = () => {
    if (!plugin) return;
    approve.mutate(
      {
        pluginId: plugin.id,
        permissions: requested.map((permission) => permission.id),
        enable,
      },
      {
        onSuccess: () => {
          toast.success(
            enable
              ? t('permissions.approvedEnabled', { name: plugin.name })
              : t('permissions.approved'),
          );
          onClose();
        },
        onError: (error: Error) => {
          if ((error as ApiError).code === 'approval_mismatch') {
            toast.error(t('permissions.changed'), {
              description: t('permissions.changedHint'),
            });
            return;
          }
          toast.error(errorMessage(error));
        },
      },
    );
  };

  const submitRevoke = () => {
    if (!plugin) return;
    revoke.mutate(plugin.id, {
      onSuccess: () => {
        toast.success(t('permissions.revoked', { name: plugin.name }));
        onClose();
      },
      onError: (error: Error) => toast.error(errorMessage(error)),
    });
  };

  return (
    <Dialog open={!!plugin} onOpenChange={(open) => !open && onClose()}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>
            {pending ? t('permissions.reviewTitle') : t('permissions.title')}
          </DialogTitle>
          <DialogDescription>
            {pending
              ? plugin?.publisher
                ? t('permissions.pendingByPublisher', {
                    name: plugin?.name,
                    version: plugin?.version,
                    publisher: plugin.publisher,
                  })
                : t('permissions.pending', {
                    name: plugin?.name,
                    version: plugin?.version,
                  })
              : t('permissions.approvedOn', {
                  name: plugin?.name,
                  date: formatDateTime(plugin?.approved_at),
                })}
          </DialogDescription>
        </DialogHeader>

        <div className="space-y-4 py-2">
          <PermissionList permissions={shown} />
          <p className="text-xs text-muted-foreground">
            {describeRuntime(plugin?.lifecycle, plugin?.resources)}
          </p>

          {pending && warnings.length > 0 && (
            <Notice tone="warning">
              <ShieldWarning />
              <div className="space-y-1">
                <p className="font-medium">{t('permissions.serverLimits')}</p>
                <ul className="space-y-1">
                  {warnings.map((warning) => (
                    <li key={warning.code}>{warning.message}</li>
                  ))}
                </ul>
              </div>
            </Notice>
          )}

          {pending && (
            <div className="flex items-start gap-3">
              <Checkbox
                id="sidecar-enable-after-approval"
                checked={enable}
                onCheckedChange={(checked) => setEnable(checked === true)}
              />
              <Label
                htmlFor="sidecar-enable-after-approval"
                className="text-sm font-normal leading-snug"
              >
                {t('permissions.enableAfter')}
              </Label>
            </div>
          )}
        </div>

        <DialogFooter>
          {pending ? (
            <>
              <Button variant="outline" onClick={onClose}>
                {t('common:actions.cancel')}
              </Button>
              <Button onClick={submitApproval} disabled={approve.isPending}>
                {enable
                  ? t('permissions.approveEnable')
                  : t('permissions.approve')}
              </Button>
            </>
          ) : (
            <>
              <Button
                variant="outline"
                className="text-destructive"
                onClick={submitRevoke}
                disabled={revoke.isPending}
              >
                {t('permissions.revoke')}
              </Button>
              <Button onClick={onClose}>{t('permissions.done')}</Button>
            </>
          )}
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
