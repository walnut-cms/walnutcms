import { Plus, Prohibit, Trash } from '@phosphor-icons/react';
import { type FormEvent, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { SettingsCard } from '@/components/settings/SettingsCard';
import { Button } from '@/components/ui/button';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Field } from '@/components/ui/field';
import { Input } from '@/components/ui/input';
import { RowAction, RowActions } from '@/components/ui/row-action';
import { SecretDialog } from '@/components/ui/secret-dialog';
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from '@/components/ui/select';
import { StatusBadge } from '@/components/ui/status-badge';
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from '@/components/ui/table';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { useSiteAPIKeyMutations, useSiteAPIKeys } from '@/hooks/useSiteAPIKeys';
import { i18n } from '@/i18n';
import type { APIKey, Site } from '@/lib/api';
import { formatDate, formatDateTime } from '@/lib/format';
import { errorMessage } from '@/lib/utils';

const DAY_MS = 24 * 60 * 60 * 1000;

const KEY_EXPIRY_OPTIONS = [
  { value: 'never', days: 0 },
  { value: '7d', days: 7 },
  { value: '30d', days: 30 },
  { value: '90d', days: 90 },
  { value: '1y', days: 365 },
] as const;

const showError = (error: Error) => toast.error(errorMessage(error));

function KeyStatus({ apiKey }: { apiKey: APIKey }) {
  if (apiKey.revoked_at)
    return (
      <StatusBadge tone="danger">
        {i18n.t('sites:apiKeys.status.revoked')}
      </StatusBadge>
    );
  if (apiKey.is_active)
    return (
      <StatusBadge tone="success">
        {i18n.t('sites:apiKeys.status.active')}
      </StatusBadge>
    );
  return <StatusBadge>{i18n.t('sites:apiKeys.status.expired')}</StatusBadge>;
}

function CreateKeyDialog({
  site,
  open,
  onOpenChange,
  onCreated,
}: {
  site: Site;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (secret: string) => void;
}) {
  const { t } = useTranslation(['sites', 'common']);
  const { create } = useSiteAPIKeyMutations(site.id);
  const [name, setName] = useState('');
  const [expiry, setExpiry] = useState<string>('never');
  const isPublic = site.api_access_mode === 'public';

  const submit = (event: FormEvent) => {
    event.preventDefault();
    const trimmed = name.trim();
    if (!trimmed) return;
    const days =
      KEY_EXPIRY_OPTIONS.find((option) => option.value === expiry)?.days ?? 0;
    create.mutate(
      {
        name: trimmed,
        expires_at: days
          ? new Date(Date.now() + days * DAY_MS).toISOString()
          : undefined,
      },
      {
        onSuccess: (key) => {
          setName('');
          setExpiry('never');
          onOpenChange(false);
          onCreated(key.key);
          toast.success(t('apiKeys.created'));
        },
        onError: showError,
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <form onSubmit={submit} className="grid gap-4">
          <DialogHeader>
            <DialogTitle>{t('apiKeys.createTitle')}</DialogTitle>
            <DialogDescription>
              {isPublic
                ? t('apiKeys.createPublicHint')
                : t('apiKeys.createHint')}
            </DialogDescription>
          </DialogHeader>
          <Field id="key-name" label={t('apiKeys.name')}>
            <Input
              id="key-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
              placeholder={t('apiKeys.namePlaceholder')}
              autoComplete="off"
            />
          </Field>
          <Field id="key-expiry" label={t('apiKeys.expires')}>
            <Select value={expiry} onValueChange={setExpiry}>
              <SelectTrigger id="key-expiry" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                {KEY_EXPIRY_OPTIONS.map((option) => (
                  <SelectItem key={option.value} value={option.value}>
                    {t(`apiKeys.expiry.${option.value}`)}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
          </Field>
          <DialogFooter>
            <Button
              type="button"
              variant="outline"
              onClick={() => onOpenChange(false)}
            >
              {t('common:actions.cancel')}
            </Button>
            <Button type="submit" disabled={!name.trim() || create.isPending}>
              {create.isPending ? t('apiKeys.creating') : t('apiKeys.create')}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function SiteAPIKeysSection({ site }: { site: Site }) {
  const { t } = useTranslation(['sites', 'common']);
  const { data: keys = [], isLoading } = useSiteAPIKeys(site.id);
  const { revoke, remove } = useSiteAPIKeyMutations(site.id);
  const { confirmDelete, dialog: confirmDialog } = useConfirmDelete();
  const [createOpen, setCreateOpen] = useState(false);
  const [secret, setSecret] = useState('');
  const [secretCopied, setSecretCopied] = useState(false);

  const handleRevoke = async (apiKey: APIKey) => {
    const confirmed = await confirmDelete({
      title: t('apiKeys.revokeTitle', { name: apiKey.name }),
      description: t('apiKeys.revokeDescription'),
      confirmLabel: t('apiKeys.revoke'),
    });
    if (!confirmed) return;
    revoke.mutate(apiKey.id, {
      onSuccess: () => toast.success(t('apiKeys.revoked')),
      onError: showError,
    });
  };

  const handleDelete = async (apiKey: APIKey) => {
    const confirmed = await confirmDelete({
      title: t('apiKeys.deleteTitle', { name: apiKey.name }),
      description: t('apiKeys.deleteDescription'),
    });
    if (!confirmed) return;
    remove.mutate(apiKey.id, {
      onSuccess: () => toast.success(t('apiKeys.deleted')),
      onError: showError,
    });
  };

  return (
    <>
      <SettingsCard
        title={t('apiKeys.title')}
        description={t('apiKeys.description')}
        action={
          <Button size="sm" onClick={() => setCreateOpen(true)}>
            <Plus />
            {t('apiKeys.new')}
          </Button>
        }
        contentClassName="divide-y-0"
      >
        {isLoading ? (
          <p className="px-5 py-8 text-center text-sm text-muted-foreground sm:px-6">
            {t('apiKeys.loading')}
          </p>
        ) : keys.length === 0 ? (
          <div className="px-5 py-10 text-center sm:px-6">
            <p className="text-sm font-medium">{t('apiKeys.empty')}</p>
            <p className="mt-1 text-sm text-muted-foreground">
              {t('apiKeys.emptyHint')}
            </p>
          </div>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>{t('apiKeys.columns.key')}</TableHead>
                <TableHead>{t('apiKeys.columns.status')}</TableHead>
                <TableHead>{t('apiKeys.columns.lastUsed')}</TableHead>
                <TableHead>{t('apiKeys.columns.expires')}</TableHead>
                <TableHead>{t('apiKeys.columns.created')}</TableHead>
                <TableHead className="w-20">
                  <span className="sr-only">
                    {t('apiKeys.columns.actions')}
                  </span>
                </TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {keys.map((apiKey) => {
                const canRevoke = apiKey.is_active && !apiKey.revoked_at;
                return (
                  <TableRow key={apiKey.id}>
                    <TableCell>
                      <div className="font-medium">{apiKey.name}</div>
                      <code className="font-mono text-xs text-muted-foreground">
                        {apiKey.key_prefix}…
                      </code>
                    </TableCell>
                    <TableCell>
                      <KeyStatus apiKey={apiKey} />
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-muted-foreground">
                      {formatDateTime(apiKey.last_used_at, t('apiKeys.never'))}
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-muted-foreground">
                      {formatDate(apiKey.expires_at, t('apiKeys.never'))}
                    </TableCell>
                    <TableCell className="whitespace-nowrap text-muted-foreground">
                      {formatDate(apiKey.created_at)}
                    </TableCell>
                    <TableCell>
                      <RowActions>
                        {canRevoke && (
                          <RowAction
                            label={t('apiKeys.revokeNamed', {
                              name: apiKey.name,
                            })}
                            onClick={() => void handleRevoke(apiKey)}
                            disabled={revoke.isPending}
                          >
                            <Prohibit />
                          </RowAction>
                        )}
                        <RowAction
                          label={t('apiKeys.deleteNamed', {
                            name: apiKey.name,
                          })}
                          destructive
                          onClick={() => void handleDelete(apiKey)}
                          disabled={remove.isPending}
                        >
                          <Trash />
                        </RowAction>
                      </RowActions>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}
      </SettingsCard>

      <CreateKeyDialog
        site={site}
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={(value) => {
          setSecretCopied(false);
          setSecret(value);
        }}
      />
      <SecretDialog
        secret={secret}
        title={t('apiKeys.secretTitle')}
        description={t('apiKeys.secretDescription')}
        copyLabel={t('apiKeys.copy')}
        acknowledgeLabel={t('apiKeys.copied')}
        copied={secretCopied}
        onCopied={() => setSecretCopied(true)}
        onAcknowledge={() => setSecret('')}
      />
      {confirmDialog}
    </>
  );
}
