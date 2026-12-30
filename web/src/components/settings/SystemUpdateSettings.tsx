import {
  ArrowClockwise,
  CheckCircle,
  DownloadSimple,
  WarningCircle,
} from '@phosphor-icons/react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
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
import { Notice } from '@/components/ui/notice';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { useSystemUpdate } from '@/hooks/useSystemUpdate';
import { i18n } from '@/i18n';
import {
  api,
  type PublishedRelease,
  type ReleaseOptions,
  type RollbackPlan,
  type RollbackTargets,
  type SystemUpdateStatus,
} from '@/lib/api';
import { formatBytes, formatDateTime, formatLongDate } from '@/lib/format';
import { queryKeys } from '@/lib/queryKeys';
import { errorMessage } from '@/lib/utils';
import { SettingRow, SettingsCard, SettingsCardFooter } from './SettingsCard';

const activePhases = new Set([
  'checking',
  'downloading',
  'backing_up',
  'installing',
  'restarting',
  'planning',
  'staging',
  'fencing',
  'protected',
  'activating',
  'verifying',
]);

function displayVersion(version?: string) {
  return version || i18n.t('settings:release.unknownVersion');
}

function formatDate(value?: string) {
  return formatDateTime(value, i18n.t('settings:release.notCheckedYet'));
}

function phaseKey(status: SystemUpdateStatus) {
  if (!status.supported) return 'unavailable';
  if (status.phase === 'restore_review') return 'restoreReview';
  if (status.action === 'restore' && activePhases.has(status.phase))
    return 'preparingRecovery';
  if (status.action === 'activate' && activePhases.has(status.phase))
    return 'activating';
  if (status.action === 'restore' && status.phase === 'complete')
    return 'timelineRestored';
  if (status.action === 'activate' && status.phase === 'complete')
    return 'activated';
  if (status.phase === 'checking') return 'checking';
  if (activePhases.has(status.phase))
    return status.action === 'rollback' ? 'rollingBack' : 'updating';
  if (status.phase === 'failed') return 'failed';
  if (status.phase === 'complete')
    return status.action === 'rollback' ? 'rolledBack' : 'updated';
  if (status.update_available) return 'updateAvailable';
  if (!status.checked_at && !status.latest_version) return 'notChecked';
  return 'upToDate';
}

function phaseLabel(status: SystemUpdateStatus) {
  return i18n.t(`settings:release.phase.${phaseKey(status)}`);
}

function phaseTone(status: SystemUpdateStatus) {
  if (!status.supported || status.phase === 'failed') return 'danger' as const;
  if (activePhases.has(status.phase)) return 'info' as const;
  if (status.phase === 'complete') return 'success' as const;
  if (status.update_available) return 'warning' as const;
  if (!status.checked_at && !status.latest_version) return 'neutral' as const;
  return 'success' as const;
}

export function SystemUpdateSettings() {
  const { t } = useTranslation(['settings', 'common']);
  const queryClient = useQueryClient();
  const [reviewPlan, setReviewPlan] = useState<RollbackPlan | null>(null);
  const [requestedVersion, setRequestedVersion] = useState('');
  const [confirmRestoreOpen, setConfirmRestoreOpen] = useState(false);
  const { data: status, isLoading } = useSystemUpdate({
    refetchInterval: (query) => {
      const current = query.state.data;
      // The controller is briefly away while it replaces itself.
      if (!current) return 5000;
      if (activePhases.has(current.phase)) return 2000;
      // The controller looks for a newer release once an operation finishes.
      return current.phase === 'complete' && !current.checked_at ? 5000 : false;
    },
  });

  const { data: rollbackTargets, isError: rollbackTargetsFailed } = useQuery({
    queryKey: ['system-rollback-targets'],
    queryFn: () => api.get<RollbackTargets>('/admin/system/rollback/targets'),
    enabled: Boolean(status?.supported),
    refetchInterval: status && activePhases.has(status.phase) ? 3000 : false,
  });

  const { data: earlierReleases, isError: earlierReleasesFailed } = useQuery({
    queryKey: ['system-earlier-releases', status?.current_version],
    queryFn: () =>
      api.get<PublishedRelease[]>('/admin/system/rollback/releases'),
    enabled: Boolean(status?.supported),
  });

  const planRollbackMutation = useMutation({
    mutationFn: (
      selection: string | { feature?: string; recovery_point_id?: string },
    ) =>
      api.post<RollbackPlan>(
        '/admin/system/rollback/plan',
        typeof selection === 'string'
          ? { target_version: selection }
          : selection,
      ),
    onSuccess: (plan) => setReviewPlan(plan),
    onError: (error: Error) => {
      queryClient.invalidateQueries({ queryKey: ['system-rollback-targets'] });
      toast.error(errorMessage(error));
    },
  });

  const { data: releaseOptions, isError: releaseOptionsFailed } = useQuery({
    queryKey: ['system-release-options'],
    queryFn: () => api.get<ReleaseOptions>('/admin/system/release/options'),
    enabled: Boolean(status?.supported),
  });

  const resumeMutation = useMutation({
    mutationFn: () =>
      api.post<SystemUpdateStatus>('/admin/system/release/resume', {
        operation_id: status?.operation_id,
      }),
    onSuccess: (next) => queryClient.setQueryData(queryKeys.systemUpdate, next),
    onError: (error: Error) => toast.error(errorMessage(error)),
  });

  const cancelRestoreMutation = useMutation({
    mutationFn: () =>
      api.post<SystemUpdateStatus>('/admin/system/recovery/cancel', {
        operation_id: status?.operation_id,
      }),
    onSuccess: (next) => {
      setConfirmRestoreOpen(false);
      queryClient.setQueryData(queryKeys.systemUpdate, next);
    },
    onError: (error: Error) => toast.error(errorMessage(error)),
  });

  const confirmRestoreMutation = useMutation({
    mutationFn: () =>
      api.post<SystemUpdateStatus>('/admin/system/recovery/confirm', {
        operation_id: status?.operation_id,
        digest: status?.restore_digest,
      }),
    onSuccess: (next) => {
      setConfirmRestoreOpen(false);
      queryClient.setQueryData(queryKeys.systemUpdate, next);
    },
    onError: (error: Error) => toast.error(errorMessage(error)),
  });

  const applyRollbackMutation = useMutation({
    mutationFn: (plan: RollbackPlan) =>
      api.post<SystemUpdateStatus>('/admin/system/rollback/apply', {
        plan_id: plan.id,
        digest: plan.digest,
      }),
    onSuccess: (next) => {
      setReviewPlan(null);
      queryClient.setQueryData(queryKeys.systemUpdate, next);
      toast.success(t('release.started'));
    },
    onError: (error: Error) => {
      setReviewPlan(null);
      queryClient.invalidateQueries({ queryKey: ['system-rollback-targets'] });
      toast.error(errorMessage(error));
    },
  });

  const checkMutation = useMutation({
    mutationFn: () =>
      api.post<SystemUpdateStatus>('/admin/system/update/check'),
    onSuccess: (next) => {
      queryClient.setQueryData(queryKeys.systemUpdate, next);
      toast.success(
        next.update_available
          ? t('release.versionAvailable', { version: next.latest_version })
          : t('release.upToDate'),
      );
    },
    onError: (error: Error) => {
      queryClient.invalidateQueries({ queryKey: queryKeys.systemUpdate });
      toast.error(errorMessage(error));
    },
  });

  if (isLoading || !status) {
    return (
      <p className="text-sm text-muted-foreground" role="status">
        {t('release.loading')}
      </p>
    );
  }

  const active =
    activePhases.has(status.phase) || status.phase === 'restore_review';
  const availableVersion = status.latest_version;
  const operationLabel = t(`release.operation.${status.action ?? 'upgrade'}`);
  const listedTargets = new Set(
    rollbackTargets?.targets.map((target) => target.version),
  );
  const otherReleases = (earlierReleases ?? []).filter(
    (release) => !listedTargets.has(release.version),
  );
  const planning =
    planRollbackMutation.isPending || applyRollbackMutation.isPending;

  return (
    <>
      <SettingsCard
        title={t('release.title')}
        description={t('release.description')}
        action={
          <StatusBadge tone={phaseTone(status)}>
            {phaseLabel(status)}
          </StatusBadge>
        }
        footer={
          status.supported ? (
            <SettingsCardFooter>
              <p className="min-w-0 flex-1 text-sm text-muted-foreground">
                {t('release.lastChecked', {
                  date: formatDate(status.checked_at),
                })}
              </p>
              <div className="flex flex-wrap items-center gap-2">
                {status.release_notes_url && (
                  <Button variant="ghost" size="sm" asChild>
                    <a
                      href={status.release_notes_url}
                      target="_blank"
                      rel="noreferrer"
                    >
                      {t('release.notes')}
                    </a>
                  </Button>
                )}
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => checkMutation.mutate()}
                  disabled={
                    active ||
                    checkMutation.isPending ||
                    applyRollbackMutation.isPending
                  }
                >
                  <ArrowClockwise />
                  {checkMutation.isPending || status.phase === 'checking'
                    ? t('release.checking')
                    : t('release.check')}
                </Button>
                {status.update_available && availableVersion && !active && (
                  <Button
                    size="sm"
                    disabled={planRollbackMutation.isPending}
                    onClick={() =>
                      planRollbackMutation.mutate(availableVersion)
                    }
                  >
                    <DownloadSimple />
                    {t('release.reviewUpdate', { version: availableVersion })}
                  </Button>
                )}
              </div>
            </SettingsCardFooter>
          ) : undefined
        }
      >
        <div className="flex items-center gap-3 px-5 py-4 sm:px-6">
          {status.phase === 'failed' || !status.supported ? (
            <WarningCircle className="size-5 shrink-0 text-destructive" />
          ) : status.update_available && status.phase !== 'complete' ? (
            <DownloadSimple className="size-5 shrink-0 text-warning" />
          ) : (
            <CheckCircle className="size-5 shrink-0 text-success" />
          )}
          <div className="min-w-0">
            <p className="text-sm font-medium">
              {t('release.current', {
                version: displayVersion(status.current_version),
              })}
            </p>
            <p className="text-sm text-muted-foreground">
              {status.message || phaseLabel(status)}
            </p>
          </div>
        </div>

        {!status.supported ? (
          <div className="px-5 py-4 sm:px-6">
            <Notice tone="danger">{status.unsupported_reason}</Notice>
          </div>
        ) : (
          <>
            <dl className="grid gap-x-8 gap-y-3 px-5 py-4 text-sm sm:grid-cols-2 sm:px-6">
              <div>
                <dt className="text-muted-foreground">
                  {status.action === 'rollback' && status.phase !== 'complete'
                    ? t('release.rollbackTarget')
                    : t('release.latestVersion')}
                </dt>
                <dd className="mt-0.5 font-medium">
                  {displayVersion(status.latest_version)}
                </dd>
              </div>
              <div>
                <dt className="text-muted-foreground">
                  {t('release.downtime')}
                </dt>
                <dd className="mt-0.5 font-medium">
                  {status.estimated_downtime_seconds
                    ? t('release.downtimeSeconds', {
                        count: status.estimated_downtime_seconds,
                      })
                    : t('release.downtimeVaries')}
                </dd>
              </div>
              {status.operation_id && (
                <div className="sm:col-span-2">
                  <dt className="text-muted-foreground">
                    {t('release.operationId')}
                  </dt>
                  <dd className="mt-0.5 break-all font-mono text-xs">
                    {status.operation_id}
                  </dd>
                </div>
              )}
            </dl>

            {/* TODO(join-beta): the "Join beta" switch goes here. See
                Agent.channel in internal/systemupdate/agent.go. */}

            {(active ||
              status.error ||
              status.progress_url ||
              (status.phase === 'failed' && status.operation_id)) && (
              <div className="space-y-3 px-5 py-4 sm:px-6">
                {active && (
                  <Notice tone="info">
                    <ArrowClockwise className="animate-spin" />
                    <div>
                      <p className="font-medium">
                        {status.phase === 'restore_review'
                          ? t('release.recoveryReady')
                          : t('release.inProgress', {
                              operation: operationLabel,
                            })}
                      </p>
                      <p>
                        {status.message} {t('release.safeToClose')}
                      </p>
                    </div>
                  </Notice>
                )}
                {status.error && (
                  <Notice tone="danger">
                    <WarningCircle />
                    <div>
                      <p className="font-medium">
                        {t('release.operationFailed', {
                          operation: operationLabel,
                        })}
                      </p>
                      <p className="break-words">{status.error}</p>
                    </div>
                  </Notice>
                )}
                {status.phase === 'restore_review' && (
                  <p className="text-sm">{t('release.recoveryVerified')}</p>
                )}
                <div className="flex flex-wrap gap-2">
                  {status.progress_url && (
                    <Button variant="outline" size="sm" asChild>
                      <a
                        href={status.progress_url}
                        target="_blank"
                        rel="noreferrer"
                      >
                        {t('release.openProgress')}
                      </a>
                    </Button>
                  )}
                  {status.phase === 'failed' && status.operation_id && (
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => resumeMutation.mutate()}
                      disabled={resumeMutation.isPending}
                    >
                      {t('release.resume')}
                    </Button>
                  )}
                  {status.phase === 'restore_review' && (
                    <Button
                      variant="outline"
                      size="sm"
                      onClick={() => setConfirmRestoreOpen(true)}
                    >
                      {t('release.reviewSwitch')}
                    </Button>
                  )}
                </div>
              </div>
            )}
          </>
        )}
      </SettingsCard>

      {status.supported && (
        <SettingsCard
          title={t('release.rollback.title')}
          description={t('release.rollback.description')}
          footer={
            earlierReleasesFailed ? (
              <SettingsCardFooter>
                <p className="text-sm text-muted-foreground">
                  {t('release.rollback.releasesUnavailable')}
                </p>
              </SettingsCardFooter>
            ) : otherReleases.length > 0 ? (
              <SettingsCardFooter>
                <div className="flex w-full flex-wrap items-center gap-2">
                  <Select
                    value={requestedVersion}
                    onValueChange={setRequestedVersion}
                  >
                    <SelectTrigger
                      size="sm"
                      className="w-64"
                      aria-label={t('release.rollback.version')}
                    >
                      <SelectValue
                        placeholder={t('release.rollback.chooseVersion')}
                      />
                    </SelectTrigger>
                    <SelectContent>
                      {otherReleases.map((release) => (
                        <SelectItem
                          key={release.version}
                          value={release.version}
                        >
                          {t('release.rollback.versionDate', {
                            version: release.version,
                            date: formatLongDate(release.published_at),
                          })}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                  <Button
                    variant="outline"
                    size="sm"
                    disabled={!requestedVersion || active || planning}
                    onClick={() =>
                      planRollbackMutation.mutate(requestedVersion)
                    }
                  >
                    {t('release.rollback.checkVersion')}
                  </Button>
                </div>
              </SettingsCardFooter>
            ) : undefined
          }
        >
          <SettingRow
            label={t('release.rollback.schema')}
            description={t('release.rollback.schemaDetail', {
              migration: rollbackTargets?.migration_head ?? '—',
              contract: rollbackTargets?.schema_contract ?? '—',
            })}
          />
          {rollbackTargetsFailed && (
            <div className="px-5 py-4 sm:px-6">
              <Notice tone="danger">
                {t('release.rollback.preflightUnavailable')}
              </Notice>
            </div>
          )}
          {rollbackTargets?.unavailable && (
            <SettingRow
              label={t('release.rollback.none')}
              description={rollbackTargets.unavailable}
            />
          )}
          {rollbackTargets?.targets.map((target) => (
            <SettingRow
              key={target.version}
              label={target.version}
              description={
                target.blocking_reasons.length > 0
                  ? target.blocking_reasons.map((reason) => (
                      <span key={reason} className="block">
                        {reason}
                      </span>
                    ))
                  : undefined
              }
            >
              <Button
                variant="outline"
                size="sm"
                disabled={!target.eligible || active || planning}
                onClick={() => planRollbackMutation.mutate(target.version)}
              >
                {t('release.rollback.review')}
              </Button>
            </SettingRow>
          ))}
        </SettingsCard>
      )}

      {status.supported && Boolean(releaseOptions?.activations.length) && (
        <SettingsCard
          title={t('release.activation.title')}
          description={t('release.activation.description')}
        >
          {releaseOptions?.activations.map((feature) => (
            <SettingRow key={feature.id} label={feature.description}>
              <Button
                size="sm"
                variant="outline"
                disabled={
                  active || feature.active || planRollbackMutation.isPending
                }
                onClick={() =>
                  planRollbackMutation.mutate({ feature: feature.id })
                }
              >
                {feature.active
                  ? t('release.activation.active')
                  : t('release.activation.review')}
              </Button>
            </SettingRow>
          ))}
        </SettingsCard>
      )}

      {status.supported && (
        <SettingsCard
          title={t('release.recovery.title')}
          description={t('release.recovery.description')}
        >
          {releaseOptionsFailed ? (
            <div className="px-5 py-4 sm:px-6">
              <Notice tone="danger">{t('release.recovery.unavailable')}</Notice>
            </div>
          ) : (
            !releaseOptions?.recovery_points.length && (
              <SettingRow
                label={t('release.recovery.none')}
                description={t('release.recovery.noneHint')}
              />
            )
          )}
          {releaseOptions?.recovery_points.map((point) => (
            <SettingRow
              key={point.operation_id}
              label={`${point.source_version} · ${formatDate(point.created_at)}`}
              description={
                <>
                  <span className="block">{point.operation_id}</span>
                  {!point.off_host && (
                    <span className="block">
                      {t('release.recovery.onHostOnly')}
                    </span>
                  )}
                </>
              }
            >
              <Button
                size="sm"
                variant="outline"
                disabled={active || planRollbackMutation.isPending}
                onClick={() =>
                  planRollbackMutation.mutate({
                    recovery_point_id: point.operation_id,
                  })
                }
              >
                {t('release.recovery.prepare')}
              </Button>
            </SettingRow>
          ))}
        </SettingsCard>
      )}

      <AlertDialog
        open={Boolean(reviewPlan)}
        onOpenChange={(open) => !open && setReviewPlan(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t(`release.plan.title.${reviewPlan?.action ?? 'rollback'}`, {
                version: reviewPlan?.target_version,
              })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t(
                `release.plan.description.${reviewPlan?.action ?? 'rollback'}`,
              )}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <dl className="space-y-1 text-xs text-muted-foreground">
            {Boolean(reviewPlan?.unavailable_features?.length) && (
              <div>
                {t('release.plan.unavailableFeatures')}
                <ul className="list-disc pl-4">
                  {reviewPlan?.unavailable_features?.map((feature) => (
                    <li key={feature}>{feature}</li>
                  ))}
                </ul>
              </div>
            )}
            {reviewPlan?.removed_targets?.map((target) => (
              <div key={target}>
                {t('release.plan.removedTarget', { version: target })}
              </div>
            ))}
            <div>
              {t('release.plan.schemaContract', {
                contract: reviewPlan?.schema_contract,
              })}
            </div>
            <div>
              {t('release.plan.assets', {
                size: reviewPlan
                  ? formatBytes(reviewPlan.estimated_asset_bytes)
                  : '—',
              })}
            </div>
            <div>
              {t('release.plan.expires', {
                date: formatDate(reviewPlan?.expires_at),
              })}
            </div>
          </dl>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common:actions.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              disabled={!reviewPlan || applyRollbackMutation.isPending}
              onClick={() =>
                reviewPlan && applyRollbackMutation.mutate(reviewPlan)
              }
            >
              {t(`release.plan.confirm.${reviewPlan?.action ?? 'rollback'}`)}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      <AlertDialog
        open={confirmRestoreOpen}
        onOpenChange={setConfirmRestoreOpen}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('release.switch.title')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('release.switch.description', {
                date: formatDate(status.recovery_created_at),
              })}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel
              disabled={cancelRestoreMutation.isPending}
              onClick={(event) => {
                event.preventDefault();
                cancelRestoreMutation.mutate();
              }}
            >
              {t('release.switch.keep')}
            </AlertDialogCancel>
            <AlertDialogAction
              disabled={confirmRestoreMutation.isPending}
              onClick={() => confirmRestoreMutation.mutate()}
            >
              {t('release.switch.confirm')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
