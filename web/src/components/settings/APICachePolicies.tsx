import { PencilSimple, Plus, Trash } from '@phosphor-icons/react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { type FormEvent, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field, fieldDescribedBy } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { RowAction, RowActions } from '@/components/ui/row-action';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { Switch } from '@/components/ui/switch';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { i18n } from '@/i18n';
import {
  type APICachePolicy,
  type APICachePolicyInput,
  api,
  withQuery,
} from '@/lib/api';
import { formatShortDuration } from '@/lib/format';
import { errorMessage } from '@/lib/utils';
import { NumberField, SettingRow, SettingsCard } from './SettingsCard';
import { rangeError } from './settingsForm';

const MAX_SECONDS = 31_536_000; // one year
const MIN_PRIORITY = -1000;
const MAX_PRIORITY = 1000;

const defaultPolicy = (siteId?: string): APICachePolicyInput => ({
  site_id: siteId || null,
  name: '',
  method: 'GET',
  path_pattern: '*',
  graphql_operation_name: null,
  cache_enabled: true,
  browser_max_age_seconds: 60,
  shared_max_age_seconds: 3600,
  stale_while_revalidate_seconds: 600,
  server_ttl_seconds: 3600,
  priority: 0,
});

function toInput(policy: APICachePolicy): APICachePolicyInput {
  return {
    site_id: policy.site_id ?? null,
    name: policy.name,
    method: policy.method,
    path_pattern: policy.path_pattern,
    graphql_operation_name: policy.graphql_operation_name ?? null,
    cache_enabled: policy.cache_enabled,
    browser_max_age_seconds: policy.browser_max_age_seconds,
    shared_max_age_seconds: policy.shared_max_age_seconds,
    stale_while_revalidate_seconds: policy.stale_while_revalidate_seconds,
    server_ttl_seconds: policy.server_ttl_seconds,
    priority: policy.priority,
  };
}

/** A short duration such as `90s`, `10m`, `1h` or `1d`; `off` for zero. */
function formatSeconds(seconds: number) {
  if (seconds <= 0) return i18n.t('settings:cache.off');
  return formatShortDuration(seconds);
}

const SECONDS_FIELDS = [
  {
    key: 'server_ttl_seconds',
    get label() {
      return i18n.t('settings:cache.fields.server');
    },
    get hint() {
      return i18n.t('settings:cache.fields.serverHint');
    },
  },
  {
    key: 'browser_max_age_seconds',
    get label() {
      return i18n.t('settings:cache.fields.browser');
    },
    get hint() {
      return i18n.t('settings:cache.fields.browserHint');
    },
  },
  {
    key: 'shared_max_age_seconds',
    get label() {
      return i18n.t('settings:cache.fields.cdn');
    },
    get hint() {
      return i18n.t('settings:cache.fields.cdnHint');
    },
  },
  {
    key: 'stale_while_revalidate_seconds',
    get label() {
      return i18n.t('settings:cache.fields.stale');
    },
    get hint() {
      return i18n.t('settings:cache.fields.staleHint');
    },
  },
] as const;

function PolicyDialog({
  policy,
  siteId,
  open,
  onOpenChange,
}: {
  /** The policy to edit, or null to add one. */
  policy: APICachePolicy | null;
  siteId?: string;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const { t } = useTranslation(['settings', 'common']);
  const mutations = useCachePolicyMutations(siteId);
  const [draft, setDraft] = useState<APICachePolicyInput>(() =>
    policy ? toInput(policy) : defaultPolicy(siteId),
  );
  const patch = (values: Partial<APICachePolicyInput>) =>
    setDraft((current) => ({ ...current, ...values }));

  const errors: Partial<Record<keyof APICachePolicyInput, string>> = {
    name: draft.name.trim() ? undefined : t('cache.nameRequired'),
    priority: rangeError(draft.priority, MIN_PRIORITY, MAX_PRIORITY),
  };
  for (const field of SECONDS_FIELDS) {
    errors[field.key] = rangeError(draft[field.key], 0, MAX_SECONDS);
  }
  const invalid = Object.values(errors).some(Boolean);
  const saving = mutations.create.isPending || mutations.update.isPending;

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (invalid) return;
    const payload: APICachePolicyInput = {
      ...draft,
      site_id: siteId || draft.site_id || null,
      name: draft.name.trim(),
      path_pattern: draft.path_pattern.trim() || '*',
      graphql_operation_name: draft.graphql_operation_name?.trim() || null,
    };
    const options = {
      onSuccess: () => {
        onOpenChange(false);
        toast.success(policy ? t('cache.saved') : t('cache.added'));
      },
      onError: (error: Error) => toast.error(errorMessage(error)),
    };
    if (policy) {
      mutations.update.mutate({ id: policy.id, payload }, options);
    } else {
      mutations.create.mutate(payload, options);
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-xl">
        <form onSubmit={submit} className="grid gap-5">
          <DialogHeader>
            <DialogTitle>
              {policy ? t('cache.editTitle') : t('cache.addTitle')}
            </DialogTitle>
            <DialogDescription>
              {t('cache.dialogDescription')}
            </DialogDescription>
          </DialogHeader>

          <div className="grid gap-4 sm:grid-cols-2">
            <Field
              id="policy-name"
              label={t('cache.name')}
              className="sm:col-span-2"
            >
              <Input
                id="policy-name"
                value={draft.name}
                onChange={(event) => patch({ name: event.target.value })}
                placeholder={t('cache.namePlaceholder')}
                autoComplete="off"
              />
            </Field>
            <Field id="policy-method" label={t('cache.method')}>
              <Select
                value={draft.method}
                onValueChange={(value) =>
                  patch({ method: value as APICachePolicy['method'] })
                }
              >
                <SelectTrigger id="policy-method" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectItem value="GET">GET</SelectItem>
                  <SelectItem value="POST">POST</SelectItem>
                  <SelectItem value="*">{t('cache.anyMethod')}</SelectItem>
                </SelectContent>
              </Select>
            </Field>
            <Field
              id="policy-path"
              label={t('cache.path')}
              hint={t('cache.pathHint')}
            >
              <Input
                id="policy-path"
                className="font-mono"
                value={draft.path_pattern}
                onChange={(event) =>
                  patch({ path_pattern: event.target.value })
                }
                placeholder="*"
                autoComplete="off"
                spellCheck={false}
                aria-describedby={fieldDescribedBy('policy-path', true)}
              />
            </Field>
            <Field
              id="policy-operation"
              label={t('cache.operation')}
              hint={t('cache.operationHint')}
              className="sm:col-span-2"
            >
              <Input
                id="policy-operation"
                className="font-mono"
                value={draft.graphql_operation_name ?? ''}
                onChange={(event) =>
                  patch({ graphql_operation_name: event.target.value })
                }
                placeholder="ArticleList"
                autoComplete="off"
                spellCheck={false}
                aria-describedby={fieldDescribedBy('policy-operation', true)}
              />
            </Field>
            {SECONDS_FIELDS.map((field) => (
              <Field
                key={field.key}
                id={`policy-${field.key}`}
                label={field.label}
                hint={field.hint}
                error={errors[field.key]}
              >
                <NumberField
                  id={`policy-${field.key}`}
                  className="sm:w-full"
                  unit={t('common:units.seconds')}
                  min={0}
                  max={MAX_SECONDS}
                  value={draft[field.key]}
                  onChange={(value) => patch({ [field.key]: value })}
                  error={errors[field.key]}
                />
              </Field>
            ))}
            <Field
              id="policy-priority"
              label={t('cache.priority')}
              hint={t('cache.priorityHint')}
              error={errors.priority}
            >
              <Input
                id="policy-priority"
                type="number"
                inputMode="numeric"
                step={1}
                className="tabular-nums"
                value={Number.isNaN(draft.priority) ? '' : draft.priority}
                onChange={(event) =>
                  patch({
                    priority:
                      event.target.value === ''
                        ? Number.NaN
                        : Number(event.target.value),
                  })
                }
                aria-invalid={errors.priority ? true : undefined}
                aria-describedby={fieldDescribedBy(
                  'policy-priority',
                  true,
                  errors.priority,
                )}
              />
            </Field>
            <div className="flex items-center gap-3 self-start sm:pt-7">
              <Switch
                id="policy-enabled"
                checked={draft.cache_enabled}
                onCheckedChange={(checked) => patch({ cache_enabled: checked })}
              />
              <label htmlFor="policy-enabled" className="text-sm font-medium">
                {t('cache.cachingOn')}
              </label>
            </div>
          </div>

          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => onOpenChange(false)}
            >
              {t('common:actions.cancel')}
            </Button>
            <Button type="submit" disabled={invalid || saving}>
              {saving
                ? t('common:actions.saving')
                : policy
                  ? t('cache.savePolicy')
                  : t('cache.addPolicy')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function useCachePolicyMutations(siteId?: string) {
  const queryClient = useQueryClient();
  const invalidate = () =>
    queryClient.invalidateQueries({
      queryKey: ['api-cache-policies', siteId || 'global'],
    });

  const create = useMutation({
    mutationFn: (payload: APICachePolicyInput) =>
      api.post<APICachePolicy>('/admin/api-cache-policies', payload),
    onSuccess: invalidate,
  });
  const update = useMutation({
    mutationFn: ({
      id,
      payload,
    }: {
      id: string;
      payload: APICachePolicyInput;
    }) => api.put<APICachePolicy>(`/admin/api-cache-policies/${id}`, payload),
    onSuccess: invalidate,
  });
  const remove = useMutation({
    mutationFn: (id: string) => api.delete(`/admin/api-cache-policies/${id}`),
    onSuccess: invalidate,
  });
  return { create, update, remove };
}

function PolicyMatch({ policy }: { policy: APICachePolicy }) {
  return (
    <span className="font-mono text-xs text-muted-foreground">
      {policy.method === '*' ? i18n.t('settings:cache.any') : policy.method}{' '}
      {policy.path_pattern}
      {policy.graphql_operation_name && ` · ${policy.graphql_operation_name}`}
    </span>
  );
}

/**
 * Cache policies as a settings group: global defaults when `siteId` is
 * absent, or one site's overrides. Each policy saves on its own.
 */
export function CachePoliciesCard({
  siteId,
  title,
  description,
}: {
  siteId?: string;
  title: string;
  description: string;
}) {
  const { t } = useTranslation(['settings', 'common']);
  const mutations = useCachePolicyMutations(siteId);
  const { confirmDelete, dialog: confirmDialog } = useConfirmDelete();
  // `editing` holds the open dialog: a policy, or null to add one.
  const [editing, setEditing] = useState<APICachePolicy | null>(null);
  const [dialogOpen, setDialogOpen] = useState(false);
  // Remounts the dialog per opening, so it starts from the stored values.
  const [dialogKey, setDialogKey] = useState(0);

  const { data: policies = [], isLoading } = useQuery({
    queryKey: ['api-cache-policies', siteId || 'global'],
    queryFn: () =>
      api.get<APICachePolicy[]>(
        withQuery('/admin/api-cache-policies', { site_id: siteId }),
      ),
  });
  const visiblePolicies = siteId
    ? policies
    : policies.filter((policy) => !policy.site_id);

  const openDialog = (policy: APICachePolicy | null) => {
    setEditing(policy);
    setDialogKey((key) => key + 1);
    setDialogOpen(true);
  };

  const setEnabled = (policy: APICachePolicy, enabled: boolean) =>
    mutations.update.mutate(
      {
        id: policy.id,
        payload: { ...toInput(policy), cache_enabled: enabled },
      },
      {
        onSuccess: () =>
          toast.success(enabled ? t('cache.turnedOn') : t('cache.turnedOff')),
        onError: (error: Error) => toast.error(errorMessage(error)),
      },
    );

  const handleDelete = async (policy: APICachePolicy) => {
    const confirmed = await confirmDelete({
      title: t('cache.deleteTitle', { name: policy.name }),
      description: t('cache.deleteDescription'),
    });
    if (!confirmed) return;
    mutations.remove.mutate(policy.id, {
      onSuccess: () => toast.success(t('cache.deleted')),
      onError: (error: Error) => toast.error(errorMessage(error)),
    });
  };

  return (
    <SettingsCard
      title={title}
      description={description}
      action={
        <Button size="sm" variant="outline" onClick={() => openDialog(null)}>
          <Plus />
          {t('cache.addPolicy')}
        </Button>
      }
    >
      {isLoading ? (
        <SettingRow label={t('cache.loading')} />
      ) : visiblePolicies.length === 0 ? (
        <SettingRow
          label={t('cache.empty')}
          description={t('cache.emptyHint')}
        />
      ) : (
        <ul aria-label={title} className="divide-y divide-border">
          {visiblePolicies.map((policy) => (
            <li
              key={policy.id}
              className="flex flex-col gap-3 px-5 py-3.5 sm:flex-row sm:items-center sm:gap-6 sm:px-6"
            >
              <div className="min-w-0 flex-1">
                <p className="truncate text-sm font-medium">{policy.name}</p>
                <PolicyMatch policy={policy} />
              </div>
              <p className="shrink-0 text-xs text-muted-foreground tabular-nums">
                {policy.cache_enabled
                  ? t('cache.summary', {
                      server: formatSeconds(policy.server_ttl_seconds),
                      browser: formatSeconds(policy.browser_max_age_seconds),
                      cdn: formatSeconds(policy.shared_max_age_seconds),
                    })
                  : t('cache.cachingOff')}
              </p>
              <div className="flex shrink-0 items-center gap-3">
                <Switch
                  aria-label={t('cache.toggleFor', { name: policy.name })}
                  checked={policy.cache_enabled}
                  onCheckedChange={(checked) => setEnabled(policy, checked)}
                  disabled={mutations.update.isPending}
                />
                <RowActions>
                  <RowAction
                    label={t('cache.editNamed', { name: policy.name })}
                    onClick={() => openDialog(policy)}
                  >
                    <PencilSimple />
                  </RowAction>
                  <RowAction
                    label={t('cache.deleteNamed', { name: policy.name })}
                    destructive
                    onClick={() => void handleDelete(policy)}
                    disabled={mutations.remove.isPending}
                  >
                    <Trash />
                  </RowAction>
                </RowActions>
              </div>
            </li>
          ))}
        </ul>
      )}
      <PolicyDialog
        key={dialogKey}
        policy={editing}
        siteId={siteId}
        open={dialogOpen}
        onOpenChange={setDialogOpen}
      />
      {confirmDialog}
    </SettingsCard>
  );
}
