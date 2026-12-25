import {
  Archive,
  ArrowClockwise,
  CaretDown,
  Trash,
  WarningCircle,
} from '@phosphor-icons/react';
import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { type ReactNode, useEffect, useId, useRef, useState } from 'react';
import { Trans, useTranslation } from 'react-i18next';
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
import { CopyButton } from '@/components/ui/copy-button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Notice } from '@/components/ui/notice';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import { Switch } from '@/components/ui/switch';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { TablePager } from '@/components/ui/table-pager';
import { useBackupConfig } from '@/hooks/useBackupConfig';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import {
  api,
  type BackupConfig,
  type BackupRun,
  type RestoreRun,
  withQuery,
} from '@/lib/api';
import { formatBytes, formatDateTime, formatList } from '@/lib/format';
import { meetsPasswordLength, PASSWORD_MIN_LENGTH } from '@/lib/passwordPolicy';
import { queryKeys } from '@/lib/queryKeys';
import { cn, errorMessage } from '@/lib/utils';
import {
  describedBy,
  SettingRow,
  SettingsCard,
  SettingsCardFooter,
  SettingsSaveFooter,
} from './SettingsCard';

const BACKUPS_PER_PAGE = 10;
const RESTORES_PER_PAGE = 5;

const BLANK_SECRETS = {
  access_key: '',
  secret_key: '',
  encryption_password: '',
  encryption_password_confirm: '',
};

type BackupDraft = BackupConfig & typeof BLANK_SECRETS;

const EMPTY_BACKUP_DRAFT: BackupDraft = {
  enabled: false,
  provider: 'r2',
  bucket: '',
  endpoint: '',
  region: '',
  prefix: 'backups',
  schedule_value: 24,
  schedule_unit: 'hours',
  retention_value: 30,
  retention_unit: 'days',
  access_key_configured: false,
  secret_key_configured: false,
  encryption_enabled: false,
  instance_paused: false,
  config_status: {
    is_configured: false,
    missing: [],
  },
  ...BLANK_SECRETS,
};

function formatArchiveSize(size: number) {
  return size ? formatBytes(size) : '—';
}

type BackupField =
  | 'provider'
  | 'bucket'
  | 'endpoint'
  | 'region'
  | 'access_key'
  | 'secret_key'
  | 'schedule_value'
  | 'schedule_unit'
  | 'retention_value'
  | 'retention_unit';

interface DraftBackupConfigStatus {
  is_configured: boolean;
  missing: BackupField[];
}

/** Why the backup password can't be saved yet, if it can't. */
function passwordProblem(draft: BackupDraft, passwordSaved: boolean) {
  if (!draft.encryption_enabled) return null;
  if (!draft.encryption_password) {
    return passwordSaved ? null : ('required' as const);
  }
  if (!meetsPasswordLength(draft.encryption_password)) {
    return 'tooShort' as const;
  }
  if (draft.encryption_password !== draft.encryption_password_confirm) {
    return 'mismatch' as const;
  }
  return null;
}

function backupStatusTone(status: BackupRun['status']) {
  switch (status) {
    case 'succeeded':
      return 'success' as const;
    case 'failed':
      return 'danger' as const;
    default:
      return 'neutral' as const;
  }
}

function FailureDetails({ reason, id }: { reason: string; id: string }) {
  const { t } = useTranslation('settings');

  // Only summarize known server errors. Keep the original message intact.
  function summary() {
    const missing = reason.match(
      /exec: "(pg_dump|pg_restore|restic)": executable file not found/,
    );
    if (missing) return t('backup.failure.missingTool', { tool: missing[1] });
    if (reason.startsWith('PostgreSQL client check failed:'))
      return t('backup.failure.clientCheck');
    if (reason.startsWith('insufficient temporary storage:'))
      return t('backup.failure.tempSpace');
    if (reason.includes('encryption password does not open'))
      return t('backup.failure.password');
    if (reason.startsWith('backup storage:'))
      return t('backup.failure.storage');
    if (reason.startsWith('pg_dump failed:')) return t('backup.failure.dump');
    if (reason.startsWith('pg_restore failed:'))
      return t('backup.failure.restore');
    return t('backup.failure.details');
  }

  return (
    <div id={id} className="space-y-1.5 whitespace-normal">
      <div className="flex items-center justify-between gap-2">
        <p className="text-sm font-medium">{summary()}</p>
        <CopyButton
          variant="ghost"
          size="xs"
          className="text-muted-foreground"
          label={t('backup.copyError')}
          showLabel
          value={reason}
        />
      </div>
      <pre className="max-h-48 overflow-y-auto overscroll-contain rounded-lg bg-muted px-3 py-2 font-mono text-xs leading-relaxed whitespace-pre-wrap text-muted-foreground wrap-anywhere">
        {reason}
      </pre>
    </div>
  );
}

function HistoryRow(
  props: { backup: BackupRun; children: ReactNode } | { restore: RestoreRun },
) {
  const { t } = useTranslation('settings');
  const [expanded, setExpanded] = useState(false);
  const detailsId = useId();
  const run = 'backup' in props ? props.backup : props.restore;
  const reason =
    run.status === 'failed' && run.error_message?.trim()
      ? run.error_message
      : undefined;
  const status = (
    <StatusBadge
      tone={backupStatusTone(run.status)}
      className={reason ? 'hover:bg-destructive-solid/20' : undefined}
    >
      {run.status === 'running' && run.phase
        ? t(`backup.phase.${run.phase}`, { percent: run.progress_percent })
        : t(`backup.status.${run.status}`)}
      {reason && (
        <CaretDown
          aria-hidden
          className={cn('size-3', expanded && 'rotate-180')}
        />
      )}
    </StatusBadge>
  );
  const badge = reason ? (
    <button
      type="button"
      className="inline-flex rounded-full align-middle outline-none focus-visible:ring-3 focus-visible:ring-ring/30"
      aria-expanded={expanded}
      aria-controls={expanded ? detailsId : undefined}
      onClick={() => setExpanded((open) => !open)}
    >
      {status}
    </button>
  ) : (
    status
  );
  const details = expanded && reason && (
    <FailureDetails id={detailsId} reason={reason} />
  );
  const date = formatDateTime(run.created_at);

  if ('restore' in props) {
    return (
      <div className="space-y-2 px-5 py-3 sm:px-6">
        <div className="flex items-center justify-between gap-3">
          {badge}
          <span className="text-sm text-muted-foreground">{date}</span>
        </div>
        {details}
      </div>
    );
  }

  return (
    <>
      <TableRow className={cn(details && 'border-b-0')}>
        <TableCell>{badge}</TableCell>
        <TableCell>
          {t(`backup.trigger.${props.backup.trigger_source}`)}
        </TableCell>
        <TableCell>{date}</TableCell>
        <TableCell>
          <div>{formatArchiveSize(props.backup.total_size_bytes)}</div>
          {props.backup.status === 'succeeded' && (
            <div className="text-xs text-muted-foreground">
              {t('backup.uploaded', {
                size: formatBytes(props.backup.stored_size_bytes),
              })}
            </div>
          )}
          {props.backup.missing_file_count > 0 && (
            <div className="text-xs text-warning">
              {t('backup.missingFiles', {
                count: props.backup.missing_file_count,
              })}
            </div>
          )}
        </TableCell>
        <TableCell className="text-right">{props.children}</TableCell>
      </TableRow>
      {details && (
        <TableRow className="hover:bg-transparent focus-within:bg-transparent">
          <TableCell colSpan={5} className="h-auto pt-0 pb-3">
            {/* Fit the visible card even when the table scrolls horizontally. */}
            <div className="sticky left-4 w-[calc(100cqw-2rem)]">{details}</div>
          </TableCell>
        </TableRow>
      )}
    </>
  );
}

/** The fields the backup form edits, to tell whether it has changes. */
function editableBackupFields(config: BackupConfig) {
  return {
    enabled: config.enabled,
    provider: config.provider,
    bucket: config.bucket,
    endpoint: config.endpoint,
    region: config.region,
    prefix: config.prefix,
    schedule_value: config.schedule_value,
    schedule_unit: config.schedule_unit,
    retention_value: config.retention_value,
    retention_unit: config.retention_unit,
    encryption_enabled: config.encryption_enabled,
  };
}

function getDraftBackupConfigStatus(
  draft: BackupDraft,
): DraftBackupConfigStatus {
  const missing: BackupField[] = [];

  if (draft.provider !== 'r2' && draft.provider !== 's3') {
    missing.push('provider');
  }
  if (!draft.bucket.trim()) {
    missing.push('bucket');
  }
  if (!draft.endpoint.trim()) {
    missing.push('endpoint');
  }
  if (draft.provider === 's3' && !draft.region.trim()) {
    missing.push('region');
  }
  if (!draft.access_key_configured && !draft.access_key.trim()) {
    missing.push('access_key');
  }
  if (!draft.secret_key_configured && !draft.secret_key.trim()) {
    missing.push('secret_key');
  }
  if (draft.schedule_value <= 0) {
    missing.push('schedule_value');
  }
  if (!['hours', 'days', 'weeks', 'months'].includes(draft.schedule_unit)) {
    missing.push('schedule_unit');
  }
  if (draft.retention_value <= 0) {
    missing.push('retention_value');
  }
  if (!['days', 'weeks', 'months'].includes(draft.retention_unit)) {
    missing.push('retention_unit');
  }

  return {
    is_configured: missing.length === 0,
    missing,
  };
}

/** Follows a backup or restore closely, and otherwise only looks now and
 * then for one that was scheduled or started elsewhere. */
function pollWhileActive(query: {
  state: { data?: { items: { status: BackupRun['status'] }[] } };
}) {
  const active = query.state.data?.items.some(
    (run) => run.status === 'pending' || run.status === 'running',
  );
  return active ? 5_000 : 30_000;
}

export function BackupSettings() {
  const { t } = useTranslation(['settings', 'common']);
  const queryClient = useQueryClient();
  const [draft, setDraft] = useState<BackupDraft>(EMPTY_BACKUP_DRAFT);
  const draftInitialized = useRef(false);
  const [restoreBackupId, setRestoreBackupId] = useState<string | null>(null);

  const { data: backupConfig } = useBackupConfig();

  const [backupPage, setBackupPage] = useState(1);
  const { data: backupRuns } = useQuery({
    queryKey: ['backups', backupPage],
    queryFn: () =>
      api.getPaginated<BackupRun>(
        withQuery('/admin/backups', {
          limit: BACKUPS_PER_PAGE,
          offset: (backupPage - 1) * BACKUPS_PER_PAGE,
        }),
      ),
    placeholderData: keepPreviousData,
    refetchInterval: pollWhileActive,
  });

  const [restorePage, setRestorePage] = useState(1);
  const { data: restoreRuns } = useQuery({
    queryKey: ['restore-runs', restorePage],
    queryFn: () =>
      api.getPaginated<RestoreRun>(
        withQuery('/admin/backups/restores', {
          limit: RESTORES_PER_PAGE,
          offset: (restorePage - 1) * RESTORES_PER_PAGE,
        }),
      ),
    placeholderData: keepPreviousData,
    refetchInterval: pollWhileActive,
  });

  useEffect(() => {
    if (!backupConfig || draftInitialized.current) {
      return;
    }

    draftInitialized.current = true;
    setDraft({ ...backupConfig, ...BLANK_SECRETS });
  }, [backupConfig]);

  const draftConfigStatus = getDraftBackupConfigStatus(draft);
  const passwordSaved = backupConfig?.encryption_enabled ?? false;
  const draftPasswordProblem = passwordProblem(draft, passwordSaved);
  const canSaveConfig =
    (!draft.enabled || draftConfigStatus.is_configured) &&
    !draftPasswordProblem;
  const backupDirty =
    backupConfig !== undefined &&
    (JSON.stringify(editableBackupFields(draft)) !==
      JSON.stringify(editableBackupFields(backupConfig)) ||
      draft.access_key !== '' ||
      draft.secret_key !== '' ||
      draft.encryption_password !== '');
  const resetDraft = () => {
    if (backupConfig) {
      setDraft({ ...backupConfig, ...BLANK_SECRETS });
    }
  };

  const saveConfigMutation = useMutation({
    mutationFn: (data: BackupDraft) =>
      api.put<BackupConfig>('/admin/backups/config', {
        enabled: data.enabled,
        provider: data.provider,
        bucket: data.bucket,
        endpoint: data.endpoint,
        region: data.region,
        prefix: data.prefix,
        schedule_value: data.schedule_value,
        schedule_unit: data.schedule_unit,
        retention_value: data.retention_value,
        retention_unit: data.retention_unit,
        access_key: data.access_key,
        secret_key: data.secret_key,
        encryption_enabled: data.encryption_enabled,
        encryption_password: data.encryption_enabled
          ? data.encryption_password
          : '',
      }),
    onSuccess: (nextConfig) => {
      queryClient.setQueryData(queryKeys.backupConfig, nextConfig);
      queryClient.invalidateQueries({ queryKey: queryKeys.backupConfig });
      queryClient.invalidateQueries({
        queryKey: queryKeys.plugin('backup.object_storage'),
      });
      setDraft({ ...nextConfig, ...BLANK_SECRETS });
      toast.success(t('backup.configSaved'));
    },
    onError: (error: Error) => {
      toast.error(errorMessage(error));
    },
  });

  const manualBackupMutation = useMutation({
    mutationFn: () => api.post<BackupRun>('/admin/backups', {}),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['backups'] });
      queryClient.invalidateQueries({ queryKey: queryKeys.backupConfig });
      toast.success(t('backup.manualStarted'));
    },
    onError: (error: Error) => {
      toast.error(errorMessage(error));
    },
  });

  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();
  const deleteBackupMutation = useMutation({
    mutationFn: (backupId: string) => api.delete(`/admin/backups/${backupId}`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['backups'] });
      toast.success(t('backup.deleted'));
    },
    onError: (error: Error) => {
      toast.error(errorMessage(error));
    },
  });

  const restoreMutation = useMutation({
    mutationFn: (backupId: string) =>
      api.post<RestoreRun>(`/admin/backups/${backupId}/restore`, {}),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['restore-runs'] });
      toast.success(t('backup.restoreStarted'));
    },
    onError: (error: Error) => {
      toast.error(errorMessage(error));
    },
  });

  return (
    <>
      <SettingsCard
        title={t('backup.title')}
        description={t('backup.description')}
        action={
          <StatusBadge tone={draft.enabled ? 'success' : 'neutral'}>
            {draft.enabled ? t('backup.active') : t('backup.inactive')}
          </StatusBadge>
        }
        footer={
          <SettingsSaveFooter
            dirty={backupDirty}
            invalid={!canSaveConfig}
            saving={saveConfigMutation.isPending}
            onSave={() => saveConfigMutation.mutate(draft)}
            onReset={resetDraft}
            saveLabel={t('backup.save')}
            note={
              draft.next_scheduled_at
                ? t('backup.next', {
                    date: formatDateTime(draft.next_scheduled_at),
                  })
                : undefined
            }
          >
            <Button
              variant="outline"
              size="sm"
              onClick={() => manualBackupMutation.mutate()}
              disabled={
                manualBackupMutation.isPending ||
                !draft.enabled ||
                !backupConfig?.config_status.is_configured
              }
            >
              <Archive />
              {t('backup.runNow')}
            </Button>
          </SettingsSaveFooter>
        }
      >
        <SettingRow
          controlId="backup_enabled"
          label={t('backup.enable')}
          description={t('backup.enableHint')}
        >
          <Switch
            id="backup_enabled"
            checked={draft.enabled}
            onCheckedChange={(checked) =>
              setDraft((d) => ({ ...d, enabled: checked }))
            }
            aria-describedby={describedBy('backup_enabled')}
          />
        </SettingRow>

        {draft.enabled && !!draftConfigStatus.missing.length && (
          <div className="px-5 py-4 sm:px-6">
            <Notice tone="warning">
              <WarningCircle />
              <div>
                <p className="font-medium">{t('backup.missing')}</p>
                <p>
                  {formatList(
                    draftConfigStatus.missing.map((field) =>
                      t(`backup.fields.${field}`),
                    ),
                  )}
                </p>
              </div>
            </Notice>
          </div>
        )}

        <SettingRow
          stacked
          label={t('backup.storage')}
          description={t('backup.storageHint')}
        >
          <div className="grid gap-4 md:grid-cols-2">
            <div className="grid gap-1.5">
              <Label htmlFor="backup_provider">
                {t('backup.fields.provider')}
              </Label>
              <Select
                value={draft.provider}
                onValueChange={(value: 'r2' | 's3') =>
                  setDraft((d) => ({ ...d, provider: value }))
                }
              >
                <SelectTrigger id="backup_provider" className="w-full">
                  <SelectValue placeholder={t('backup.chooseProvider')} />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="r2">Cloudflare R2</SelectItem>
                  <SelectItem value="s3">AWS S3</SelectItem>
                </SelectContent>
              </Select>
            </div>
            <div className="grid gap-1.5">
              <Label htmlFor="backup_bucket">{t('backup.fields.bucket')}</Label>
              <Input
                id="backup_bucket"
                value={draft.bucket}
                onChange={(e) =>
                  setDraft((d) => ({ ...d, bucket: e.target.value }))
                }
                placeholder="cms-backups"
              />
            </div>
            <div className="grid gap-1.5">
              <Label htmlFor="backup_endpoint">
                {t('backup.fields.endpoint')}
              </Label>
              <Input
                id="backup_endpoint"
                value={draft.endpoint}
                onChange={(e) =>
                  setDraft((d) => ({ ...d, endpoint: e.target.value }))
                }
                placeholder="https://account.r2.cloudflarestorage.com"
              />
            </div>
            <div className="grid gap-1.5">
              <Label htmlFor="backup_prefix">{t('backup.prefix')}</Label>
              <Input
                id="backup_prefix"
                value={draft.prefix}
                onChange={(e) =>
                  setDraft((d) => ({ ...d, prefix: e.target.value }))
                }
                placeholder="backups"
              />
            </div>
            {draft.provider === 's3' && (
              <div className="grid gap-1.5 md:col-span-2">
                <Label htmlFor="backup_region">
                  {t('backup.fields.region')}
                </Label>
                <Input
                  id="backup_region"
                  value={draft.region}
                  onChange={(e) =>
                    setDraft((d) => ({ ...d, region: e.target.value }))
                  }
                  placeholder="us-east-1"
                />
              </div>
            )}
          </div>
        </SettingRow>

        <SettingRow
          stacked
          label={t('backup.accessKeys')}
          description={
            draft.access_key_configured && draft.secret_key_configured
              ? t('backup.keysStored')
              : t('backup.keysHint')
          }
        >
          <div className="grid gap-4 md:grid-cols-2">
            <div className="grid gap-1.5">
              <Label htmlFor="backup_access_key">
                {t('backup.fields.access_key')}
              </Label>
              <Input
                id="backup_access_key"
                type="password"
                autoComplete="off"
                value={draft.access_key}
                onChange={(e) =>
                  setDraft((d) => ({ ...d, access_key: e.target.value }))
                }
                placeholder={
                  draft.access_key_configured
                    ? t('backup.keepCurrent')
                    : t('backup.fields.access_key')
                }
              />
            </div>
            <div className="grid gap-1.5">
              <Label htmlFor="backup_secret_key">
                {t('backup.fields.secret_key')}
              </Label>
              <Input
                id="backup_secret_key"
                type="password"
                autoComplete="off"
                value={draft.secret_key}
                onChange={(e) =>
                  setDraft((d) => ({ ...d, secret_key: e.target.value }))
                }
                placeholder={
                  draft.secret_key_configured
                    ? t('backup.keepCurrent')
                    : t('backup.fields.secret_key')
                }
              />
            </div>
          </div>
        </SettingRow>

        <SettingRow
          controlId="backup_encryption"
          label={t('backup.encryption')}
          description={t('backup.encryptionHint')}
        >
          <Switch
            id="backup_encryption"
            checked={draft.encryption_enabled}
            onCheckedChange={(checked) =>
              setDraft((d) => ({ ...d, encryption_enabled: checked }))
            }
            aria-describedby={describedBy('backup_encryption')}
          />
        </SettingRow>

        {draft.encryption_enabled && (
          <SettingRow
            stacked
            label={t('backup.password')}
            description={
              passwordSaved
                ? t('backup.passwordStored')
                : t('backup.passwordHint', { count: PASSWORD_MIN_LENGTH })
            }
          >
            <div className="grid gap-4">
              <div className="grid gap-4 md:grid-cols-2">
                <div className="grid gap-1.5">
                  <Label htmlFor="backup_password">
                    {t('backup.fields.encryption_password')}
                  </Label>
                  <Input
                    id="backup_password"
                    type="password"
                    autoComplete="new-password"
                    value={draft.encryption_password}
                    onChange={(e) =>
                      setDraft((d) => ({
                        ...d,
                        encryption_password: e.target.value,
                      }))
                    }
                    placeholder={
                      passwordSaved ? t('backup.keepCurrent') : undefined
                    }
                    aria-invalid={
                      draftPasswordProblem === 'tooShort' || undefined
                    }
                  />
                </div>
                <div className="grid gap-1.5">
                  <Label htmlFor="backup_password_confirm">
                    {t('backup.fields.encryption_password_confirm')}
                  </Label>
                  <Input
                    id="backup_password_confirm"
                    type="password"
                    autoComplete="new-password"
                    value={draft.encryption_password_confirm}
                    onChange={(e) =>
                      setDraft((d) => ({
                        ...d,
                        encryption_password_confirm: e.target.value,
                      }))
                    }
                    disabled={!draft.encryption_password}
                    aria-invalid={
                      draftPasswordProblem === 'mismatch' || undefined
                    }
                  />
                </div>
              </div>
              {draftPasswordProblem && (
                <p className="text-sm text-destructive">
                  {t(`backup.passwordProblem.${draftPasswordProblem}`, {
                    count: PASSWORD_MIN_LENGTH,
                  })}
                </p>
              )}
              <Notice tone="warning">
                <WarningCircle />
                <div>
                  <p className="font-medium">{t('backup.passwordLossTitle')}</p>
                  <p>{t('backup.passwordLoss')}</p>
                </div>
              </Notice>
            </div>
          </SettingRow>
        )}

        {!draft.encryption_enabled && passwordSaved && (
          <div className="px-5 py-4 sm:px-6">
            <Notice tone="warning">
              <WarningCircle />
              <p>{t('backup.passwordRemove')}</p>
            </Notice>
          </div>
        )}

        <SettingRow
          stacked
          label={t('backup.schedule')}
          description={t('backup.scheduleHint')}
        >
          <div className="grid gap-4 md:grid-cols-2">
            <fieldset className="grid gap-1.5">
              <legend className="mb-1.5 text-sm font-medium">
                {t('backup.runEvery')}
              </legend>
              <div className="grid grid-cols-[6rem_1fr] gap-2">
                <Input
                  type="number"
                  min={1}
                  aria-label={t('backup.fields.schedule_value')}
                  value={draft.schedule_value}
                  onChange={(e) =>
                    setDraft((d) => ({
                      ...d,
                      schedule_value: Number.parseInt(e.target.value, 10) || 1,
                    }))
                  }
                />
                <Select
                  value={draft.schedule_unit}
                  onValueChange={(value: BackupDraft['schedule_unit']) =>
                    setDraft((d) => ({ ...d, schedule_unit: value }))
                  }
                >
                  <SelectTrigger
                    aria-label={t('backup.fields.schedule_unit')}
                    className="w-full"
                  >
                    <SelectValue placeholder={t('backup.unit')} />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="hours">
                      {t('backup.units.hours')}
                    </SelectItem>
                    <SelectItem value="days">
                      {t('backup.units.days')}
                    </SelectItem>
                    <SelectItem value="weeks">
                      {t('backup.units.weeks')}
                    </SelectItem>
                    <SelectItem value="months">
                      {t('backup.units.months')}
                    </SelectItem>
                  </SelectContent>
                </Select>
              </div>
            </fieldset>
            <fieldset className="grid gap-1.5">
              <legend className="mb-1.5 text-sm font-medium">
                {t('backup.keepFor')}
              </legend>
              <div className="grid grid-cols-[6rem_1fr] gap-2">
                <Input
                  type="number"
                  min={1}
                  aria-label={t('backup.fields.retention_value')}
                  value={draft.retention_value}
                  onChange={(e) =>
                    setDraft((d) => ({
                      ...d,
                      retention_value: Number.parseInt(e.target.value, 10) || 1,
                    }))
                  }
                />
                <Select
                  value={draft.retention_unit}
                  onValueChange={(value: BackupDraft['retention_unit']) =>
                    setDraft((d) => ({ ...d, retention_unit: value }))
                  }
                >
                  <SelectTrigger
                    aria-label={t('backup.fields.retention_unit')}
                    className="w-full"
                  >
                    <SelectValue placeholder={t('backup.unit')} />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectItem value="days">
                      {t('backup.units.days')}
                    </SelectItem>
                    <SelectItem value="weeks">
                      {t('backup.units.weeks')}
                    </SelectItem>
                    <SelectItem value="months">
                      {t('backup.units.months')}
                    </SelectItem>
                  </SelectContent>
                </Select>
              </div>
            </fieldset>
          </div>
        </SettingRow>
      </SettingsCard>

      <SettingsCard
        title={t('backup.history')}
        description={t('backup.historyHint')}
        contentClassName="@container"
        footer={
          <SettingsCardFooter>
            <p className="text-sm text-muted-foreground">
              {backupConfig?.last_successful_backup ? (
                <Trans
                  t={t}
                  i18nKey="backup.lastSuccessful"
                  values={{
                    date: formatDateTime(
                      backupConfig.last_successful_backup.completed_at,
                    ),
                    sites: t('backup.sites', {
                      count: backupConfig.last_successful_backup.site_count,
                    }),
                    assets: t('backup.assets', {
                      count: backupConfig.last_successful_backup.asset_count,
                    }),
                    size: formatArchiveSize(
                      backupConfig.last_successful_backup.total_size_bytes,
                    ),
                  }}
                  components={{
                    strong: <span className="font-medium text-foreground" />,
                  }}
                />
              ) : (
                t('backup.noneSucceeded')
              )}
            </p>
          </SettingsCardFooter>
        }
      >
        {backupRuns?.items.length ? (
          <>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>{t('backup.columns.status')}</TableHead>
                  <TableHead>{t('backup.columns.trigger')}</TableHead>
                  <TableHead>{t('backup.columns.created')}</TableHead>
                  <TableHead>{t('backup.columns.size')}</TableHead>
                  <TableHead className="text-right">
                    {t('backup.columns.actions')}
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {backupRuns.items.map((run) => (
                  <HistoryRow key={run.id} backup={run}>
                    <div className="inline-flex items-center gap-1">
                      <Button
                        variant="outline"
                        size="xs"
                        disabled={
                          run.status !== 'succeeded' ||
                          restoreMutation.isPending
                        }
                        onClick={() => setRestoreBackupId(run.id)}
                      >
                        <ArrowClockwise />
                        {t('backup.restore')}
                      </Button>
                      <Button
                        variant="ghost"
                        size="icon-xs"
                        aria-label={t('backup.deleteLabel')}
                        className="text-muted-foreground hover:bg-destructive-solid/10 hover:text-destructive"
                        disabled={
                          run.status === 'running' ||
                          deleteBackupMutation.isPending
                        }
                        onClick={async () => {
                          const confirmed = await confirmDelete({
                            title: t('backup.deleteTitle', {
                              date: formatDateTime(run.created_at),
                            }),
                            description: t('backup.deleteDescription'),
                          });
                          if (confirmed) deleteBackupMutation.mutate(run.id);
                        }}
                      >
                        <Trash />
                      </Button>
                    </div>
                  </HistoryRow>
                ))}
              </TableBody>
            </Table>
            <TablePager
              page={backupPage}
              pageSize={BACKUPS_PER_PAGE}
              total={backupRuns.total}
              rows={(count) => t('backup.rows', { count })}
              onPageChange={setBackupPage}
            />
          </>
        ) : (
          <SettingRow
            label={t('backup.empty')}
            description={t('backup.emptyHint')}
          />
        )}
      </SettingsCard>

      <SettingsCard
        title={t('backup.restoreHistory')}
        description={t('backup.restoreHistoryHint')}
      >
        {restoreRuns?.items.length ? (
          <>
            {restoreRuns.items.map((run) => (
              <HistoryRow key={run.id} restore={run} />
            ))}
            <TablePager
              page={restorePage}
              pageSize={RESTORES_PER_PAGE}
              total={restoreRuns.total}
              rows={(count) => t('backup.restoreRows', { count })}
              onPageChange={setRestorePage}
            />
          </>
        ) : (
          <SettingRow
            label={t('backup.noRestores')}
            description={t('backup.noRestoresHint')}
          />
        )}
      </SettingsCard>

      <AlertDialog
        open={!!restoreBackupId}
        onOpenChange={() => setRestoreBackupId(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>{t('backup.restoreTitle')}</AlertDialogTitle>
            <AlertDialogDescription>
              {t('backup.restoreDescription')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common:actions.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => {
                if (restoreBackupId) {
                  restoreMutation.mutate(restoreBackupId);
                  setRestoreBackupId(null);
                }
              }}
              variant="destructive"
            >
              {t('backup.startRestore')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      {confirmDeleteDialog}
    </>
  );
}
