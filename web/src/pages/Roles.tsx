import { LockSimple, PencilSimple, Plus, Trash } from '@phosphor-icons/react';
import { useEffect, useMemo, useState } from 'react';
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
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from '@/components/ui/card';
import { Checkbox } from '@/components/ui/checkbox';
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import {
  Page,
  PageActions,
  PageDescription,
  PageHeader,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import { Skeleton } from '@/components/ui/skeleton';
import { Textarea } from '@/components/ui/textarea';
import {
  useCreateRole,
  useDeleteRole,
  useRoles,
  useUpdateRole,
} from '@/hooks/useRoles';
import type { PermissionGroup, Role } from '@/lib/api';
import { cn, errorMessage } from '@/lib/utils';

const SUPER_ADMIN = 'super_admin';

type Draft = Record<string, Set<string>>;

function buildDraft(roles: Role[]): Draft {
  const draft: Draft = {};
  for (const role of roles) {
    draft[role.key] = new Set(role.permissions);
  }
  return draft;
}

export function Roles() {
  const { t } = useTranslation(['users', 'common']);
  const { data, isLoading } = useRoles();
  const createRole = useCreateRole();
  const updateRole = useUpdateRole();
  const deleteRole = useDeleteRole();

  const roles = useMemo(() => data?.roles ?? [], [data]);
  const catalog: PermissionGroup[] = data?.permission_catalog ?? [];

  // Editable matrix state: roleKey -> set of granted permission keys.
  const [draft, setDraft] = useState<Draft>({});

  const [createOpen, setCreateOpen] = useState(false);
  const [newName, setNewName] = useState('');
  const [newDescription, setNewDescription] = useState('');
  const [newPerms, setNewPerms] = useState<Set<string>>(new Set());

  const [editRole, setEditRole] = useState<Role | null>(null);
  const [editName, setEditName] = useState('');
  const [editDescription, setEditDescription] = useState('');

  const [deleteTarget, setDeleteTarget] = useState<Role | null>(null);

  const dirtyKeys = useMemo(() => {
    const dirty = new Set<string>();
    for (const role of roles) {
      if (role.key === SUPER_ADMIN) continue;
      const original = new Set(role.permissions);
      const current = draft[role.key];
      if (!current) continue;
      if (
        current.size !== original.size ||
        [...current].some((p) => !original.has(p))
      ) {
        dirty.add(role.key);
      }
    }
    return dirty;
  }, [roles, draft]);

  useEffect(() => {
    if (dirtyKeys.size === 0) {
      setDraft(buildDraft(roles));
    }
  }, [dirtyKeys.size, roles]);

  const togglePermission = (roleKey: string, perm: string) => {
    if (roleKey === SUPER_ADMIN) return;
    setDraft((prev) => {
      const next = new Set(prev[roleKey] ?? []);
      if (next.has(perm)) next.delete(perm);
      else next.add(perm);
      return { ...prev, [roleKey]: next };
    });
  };

  const handleSaveMatrix = async () => {
    try {
      await Promise.all(
        [...dirtyKeys].map((key) => {
          const role = roles.find((r) => r.key === key);
          if (!role) return Promise.resolve();
          return updateRole.mutateAsync({
            key,
            name: role.name,
            description: role.description,
            permissions: [...(draft[key] ?? [])],
          });
        }),
      );
      toast.success(t('roles.permissionsUpdated'));
    } catch {
      toast.error(t('roles.permissionsFailed'));
    }
  };

  const handleCreate = async () => {
    if (!newName.trim()) return;
    try {
      await createRole.mutateAsync({
        name: newName.trim(),
        description: newDescription.trim(),
        permissions: [...newPerms],
      });
      toast.success(t('roles.created'));
      setCreateOpen(false);
      setNewName('');
      setNewDescription('');
      setNewPerms(new Set());
    } catch (error) {
      toast.error(errorMessage(error, t('roles.createFailed')));
    }
  };

  const handleEditSave = async () => {
    if (!editRole) return;
    try {
      await updateRole.mutateAsync({
        key: editRole.key,
        name: editName.trim() || editRole.name,
        description: editDescription.trim(),
        permissions: [...(draft[editRole.key] ?? editRole.permissions)],
      });
      toast.success(t('roles.updated'));
      setEditRole(null);
    } catch {
      toast.error(t('roles.updateFailed'));
    }
  };

  const handleDelete = async () => {
    if (!deleteTarget) return;
    try {
      await deleteRole.mutateAsync(deleteTarget.key);
      toast.success(t('roles.deleted'));
      setDeleteTarget(null);
    } catch (error) {
      toast.error(errorMessage(error, t('roles.deleteFailed')));
    }
  };

  const toggleNewPerm = (perm: string) => {
    setNewPerms((prev) => {
      const next = new Set(prev);
      if (next.has(perm)) next.delete(perm);
      else next.add(perm);
      return next;
    });
  };

  if (isLoading) {
    return (
      <div className="space-y-6">
        <Skeleton className="h-10 w-64" />
        <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          {Array.from({ length: 3 }).map((_, i) => (
            <Skeleton key={i} className="h-28 w-full rounded-xl" />
          ))}
        </div>
        <Skeleton className="h-96 w-full rounded-xl" />
      </div>
    );
  }

  return (
    <Page>
      <PageHeader>
        <PageHeading>
          <PageTitle>{t('roles.title')}</PageTitle>
          <PageDescription>{t('roles.description')}</PageDescription>
        </PageHeading>
        <PageActions>
          <Button onClick={() => setCreateOpen(true)}>
            <Plus className="h-4 w-4" />
            {t('roles.new')}
          </Button>
        </PageActions>
      </PageHeader>

      <Card>
        <CardHeader>
          <CardTitle>{t('roles.matrix.title')}</CardTitle>
          <CardDescription>{t('roles.matrix.description')}</CardDescription>
          {dirtyKeys.size > 0 && (
            <CardAction className="flex items-center gap-2">
              <span className="text-xs text-muted-foreground">
                {t('roles.matrix.changed', { count: dirtyKeys.size })}
              </span>
              <Button
                size="sm"
                onClick={handleSaveMatrix}
                disabled={updateRole.isPending}
              >
                {updateRole.isPending
                  ? t('common:actions.saving')
                  : t('roles.matrix.save')}
              </Button>
            </CardAction>
          )}
        </CardHeader>
        <CardContent className="p-0 sm:p-0">
          <div className="max-h-[55dvh] overflow-auto overscroll-contain">
            <table className="w-full text-sm">
              <thead className="sticky top-0 z-20 bg-card dark:bg-surface-raised">
                <tr className="border-b border-border/70 bg-muted/30">
                  <th className="sticky left-0 z-10 bg-card dark:bg-surface-raised px-4 py-2 text-left font-medium text-muted-foreground">
                    {t('roles.matrix.permission')}
                  </th>
                  {roles.map((role) => (
                    <th
                      key={role.key}
                      className="px-3 py-2 text-center font-medium whitespace-nowrap"
                    >
                      {role.name}
                    </th>
                  ))}
                </tr>
              </thead>
              <tbody>
                {catalog.map((group) => (
                  <FragmentGroup
                    key={group.resource}
                    group={group}
                    roles={roles}
                    draft={draft}
                    onToggle={togglePermission}
                  />
                ))}
              </tbody>
            </table>
          </div>
        </CardContent>
      </Card>

      <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
        {roles.map((role) => (
          <Card key={role.key}>
            <CardContent className="flex h-full flex-col justify-between p-4">
              <div className="flex items-start justify-between gap-2">
                <div className="min-w-0">
                  <div className="flex items-center gap-2">
                    <h3 className="font-medium">{role.name}</h3>
                    {role.is_system && (
                      <Badge variant="outline" className="gap-1 text-xs">
                        <LockSimple className="h-3 w-3" />
                        {t('roles.system')}
                      </Badge>
                    )}
                  </div>
                  <p className="mt-1 text-sm text-muted-foreground line-clamp-2">
                    {role.description || t('roles.noDescription')}
                  </p>
                </div>
                <Badge className="shrink-0">
                  {t('roles.members', { count: role.member_count })}
                </Badge>
              </div>
              <div className="mt-3 flex items-center gap-1">
                {role.key !== SUPER_ADMIN && (
                  <Button
                    variant="ghost"
                    size="sm"
                    className="-ml-3"
                    onClick={() => {
                      setEditRole(role);
                      setEditName(role.name);
                      setEditDescription(role.description);
                    }}
                  >
                    <PencilSimple className="h-3.5 w-3.5" />
                    {t('common:actions.edit')}
                  </Button>
                )}
                {!role.is_system && (
                  <Button
                    variant="ghost"
                    size="sm"
                    className="text-muted-foreground hover:bg-destructive-solid/10 hover:text-destructive"
                    onClick={() => setDeleteTarget(role)}
                  >
                    <Trash className="h-3.5 w-3.5" />
                    {t('common:actions.delete')}
                  </Button>
                )}
              </div>
            </CardContent>
          </Card>
        ))}
      </div>

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="max-w-2xl max-h-[85vh] overflow-y-auto">
          <DialogHeader>
            <DialogTitle>{t('roles.new')}</DialogTitle>
          </DialogHeader>
          <div className="space-y-4">
            <div className="space-y-2">
              <Label htmlFor="role-name">{t('roles.fields.name')}</Label>
              <Input
                id="role-name"
                value={newName}
                onChange={(e) => setNewName(e.target.value)}
                placeholder={t('roles.fields.namePlaceholder')}
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="role-desc">{t('roles.fields.description')}</Label>
              <Textarea
                id="role-desc"
                value={newDescription}
                onChange={(e) => setNewDescription(e.target.value)}
                placeholder={t('roles.fields.descriptionPlaceholder')}
                rows={2}
              />
            </div>
            <div className="space-y-3">
              <Label>{t('roles.fields.permissions')}</Label>
              {catalog.map((group) => (
                <div key={group.resource}>
                  <div className="text-xs font-medium text-muted-foreground">
                    {group.resource}
                  </div>
                  <div className="mt-1.5 flex flex-wrap gap-x-4 gap-y-2">
                    {group.permissions.map((perm) => (
                      <label
                        key={perm.key}
                        className="flex items-center gap-2 text-sm"
                      >
                        <Checkbox
                          checked={newPerms.has(perm.key)}
                          onCheckedChange={() => toggleNewPerm(perm.key)}
                        />
                        {perm.label}
                      </label>
                    ))}
                  </div>
                </div>
              ))}
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setCreateOpen(false)}>
              {t('common:actions.cancel')}
            </Button>
            <Button
              onClick={handleCreate}
              disabled={createRole.isPending || !newName.trim()}
            >
              {t('roles.create')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={!!editRole}
        onOpenChange={(open) => !open && setEditRole(null)}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('roles.editTitle')}</DialogTitle>
          </DialogHeader>
          <div className="space-y-4">
            <div className="space-y-2">
              <Label htmlFor="edit-name">{t('roles.fields.name')}</Label>
              <Input
                id="edit-name"
                value={editName}
                onChange={(e) => setEditName(e.target.value)}
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="edit-desc">{t('roles.fields.description')}</Label>
              <Textarea
                id="edit-desc"
                value={editDescription}
                onChange={(e) => setEditDescription(e.target.value)}
                rows={2}
              />
            </div>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setEditRole(null)}>
              {t('common:actions.cancel')}
            </Button>
            <Button onClick={handleEditSave} disabled={updateRole.isPending}>
              {t('common:actions.save')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <AlertDialog
        open={!!deleteTarget}
        onOpenChange={(open) => !open && setDeleteTarget(null)}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('roles.deleteDialog.title', { name: deleteTarget?.name })}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('roles.deleteDialog.description')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common:actions.cancel')}</AlertDialogCancel>
            <AlertDialogAction onClick={handleDelete} variant="destructive">
              {t('common:actions.delete')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Page>
  );
}

function FragmentGroup({
  group,
  roles,
  draft,
  onToggle,
}: {
  group: PermissionGroup;
  roles: Role[];
  draft: Draft;
  onToggle: (roleKey: string, perm: string) => void;
}) {
  const { t } = useTranslation('users');
  return (
    <>
      <tr className="border-b border-border/50 bg-muted/10">
        <td
          colSpan={roles.length + 1}
          className="px-4 py-1.5 text-xs font-semibold"
        >
          {group.resource}
        </td>
      </tr>
      {group.permissions.map((perm) => (
        <tr key={perm.key} className="border-b border-border/40">
          <td className="sticky left-0 z-10 bg-card px-4 py-2 text-foreground dark:bg-surface-raised">
            {perm.label}
          </td>
          {roles.map((role) => {
            const granted =
              role.key === SUPER_ADMIN ||
              (draft[role.key]?.has(perm.key) ?? false);
            return (
              // The whole cell is the click target, not just the 16px box.
              <td key={role.key} className="p-0 text-center">
                <label
                  className={cn(
                    'flex justify-center px-3 py-2 transition-colors',
                    role.key === SUPER_ADMIN
                      ? 'cursor-not-allowed'
                      : 'cursor-pointer hover:bg-accent',
                  )}
                >
                  <Checkbox
                    aria-label={t('roles.matrix.cellLabel', {
                      resource: group.resource,
                      permission: perm.label,
                      role: role.name,
                    })}
                    checked={granted}
                    disabled={role.key === SUPER_ADMIN}
                    onCheckedChange={() => onToggle(role.key, perm.key)}
                  />
                </label>
              </td>
            );
          })}
        </tr>
      ))}
    </>
  );
}
