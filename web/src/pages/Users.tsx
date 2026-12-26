import {
  EnvelopeSimple,
  Eye,
  MagnifyingGlass,
  Plus,
  ShieldSlash,
  Trash,
  UserCircleCheck,
  UserCircleMinus,
} from '@phosphor-icons/react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useMemo, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { DataTableFrame } from '@/components/ui/data-table-frame';
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from '@/components/ui/dialog';
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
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
import { PasswordInput } from '@/components/ui/password-input';
import { RowMenuButton } from '@/components/ui/row-action';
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
import { useAuth } from '@/contexts/AuthContext';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { useDebouncedValue } from '@/hooks/useDebouncedValue';
import { useRoles } from '@/hooks/useRoles';
import { useSites } from '@/hooks/useSites';
import {
  api,
  hasPermission,
  type User,
  type UserSiteRole,
  withQuery,
} from '@/lib/api';
import { roleLabel as builtInRoleLabel, USER_ROLES } from '@/lib/constants';
import { formatDate, formatDateTime } from '@/lib/format';
import { PASSWORD_MIN_LENGTH } from '@/lib/passwordPolicy';
import { queryKeys } from '@/lib/queryKeys';
import { errorMessage } from '@/lib/utils';

interface UserListResponse {
  data: User[];
  total: number;
  page: number;
  per_page: number;
  total_pages: number;
  /** Whether new users can be emailed a link to set their password. */
  invitations_available?: boolean;
}

interface CreateUserRequest {
  name: string;
  email: string;
  password?: string;
  role: string;
  site_id: string;
}

export function Users() {
  const { t } = useTranslation(['users', 'common']);
  const [search, setSearch] = useState('');
  const [roleFilter, setRoleFilter] = useState<string>('all');
  const [statusFilter, setStatusFilter] = useState<string>('all');
  const [page, setPage] = useState(1);
  const [selectedUser, setSelectedUser] = useState<User | null>(null);
  const [showUserDialog, setShowUserDialog] = useState(false);
  const [showCreateDialog, setShowCreateDialog] = useState(false);
  const [siteAssignmentId, setSiteAssignmentId] = useState('');
  const [createForm, setCreateForm] = useState({
    name: '',
    email: '',
    password: '',
    role: 'author',
    site_id: '',
  });

  const { user: currentUser } = useAuth();
  const queryClient = useQueryClient();

  // Role options come from the DB-backed roles API; fall back to the static
  // labels if roles haven't loaded (or the caller lacks permission to list them).
  // Anyone who can view users may read the role catalogue.
  const { data: rolesData } = useRoles({
    enabled: hasPermission(currentUser, 'users:view'),
  });
  const roleOptions = useMemo(() => {
    if (rolesData?.roles?.length) {
      return rolesData.roles.map((role) => ({
        key: role.key,
        label: role.name,
      }));
    }
    return Object.entries(USER_ROLES).map(([key, value]) => ({
      key,
      label: value.label,
    }));
  }, [rolesData]);
  const roleLabel = (key: string) =>
    rolesData?.roles?.find((role) => role.key === key)?.name ||
    builtInRoleLabel(key);

  const debouncedSearch = useDebouncedValue(search);
  const { data, isLoading } = useQuery({
    queryKey: [
      ...queryKeys.users,
      debouncedSearch,
      roleFilter,
      statusFilter,
      page,
    ],
    queryFn: () =>
      api.get<UserListResponse>(
        withQuery('/admin/users', {
          search: debouncedSearch,
          role: roleFilter === 'all' ? undefined : roleFilter,
          status: statusFilter === 'all' ? undefined : statusFilter,
          page,
        }),
      ),
  });

  const { data: sites = [] } = useSites();

  const { data: userSiteRoles = [] } = useQuery({
    queryKey: ['user-site-roles', selectedUser?.id],
    queryFn: () =>
      api.get<UserSiteRole[]>(`/admin/users/${selectedUser?.id}/sites`),
    enabled: showUserDialog && !!selectedUser,
  });

  const updateUserMutation = useMutation({
    mutationFn: ({ id, data }: { id: string; data: Partial<User> }) =>
      api.put(`/admin/users/${id}`, data),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.users });
      toast.success(t('toasts.updated'));
      setShowUserDialog(false);
    },
    onError: (error: Error) => {
      toast.error(errorMessage(error));
    },
  });

  const approveUserMutation = useMutation({
    mutationFn: (id: string) => api.post(`/admin/users/${id}/approve`, {}),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.users });
      toast.success(t('toasts.approved'));
    },
    onError: (error: Error) => {
      toast.error(errorMessage(error));
    },
  });

  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();
  const deleteUserMutation = useMutation({
    mutationFn: (id: string) => api.delete(`/admin/users/${id}`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.users });
      toast.success(t('toasts.deleted'));
    },
    onError: (error: Error) => {
      toast.error(errorMessage(error));
    },
  });

  const resetTwoFactorMutation = useMutation({
    mutationFn: (id: string) => api.delete(`/admin/users/${id}/two-factor`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.users });
      setSelectedUser((current) =>
        current ? { ...current, two_factor_enabled: false } : current,
      );
      toast.success(t('toasts.twoFactorReset'));
    },
    onError: (error: Error) => toast.error(errorMessage(error)),
  });

  const createUserMutation = useMutation({
    mutationFn: (payload: CreateUserRequest) =>
      api.post<User & { invitation_sent?: boolean }>('/admin/users', payload),
    onSuccess: (created) => {
      queryClient.invalidateQueries({ queryKey: queryKeys.users });
      toast.success(
        created.invitation_sent
          ? t('toasts.createdInvited')
          : t('toasts.created'),
      );
      setCreateForm({
        name: '',
        email: '',
        password: '',
        role: 'author',
        site_id: '',
      });
      setShowCreateDialog(false);
    },
    onError: (error: Error) => {
      toast.error(errorMessage(error));
    },
  });

  const sendInvitationMutation = useMutation({
    mutationFn: (user: User) =>
      api.post(`/admin/users/${user.id}/invitation`, {}),
    onSuccess: (_, user) => {
      toast.success(t('toasts.invitationSent', { email: user.email }));
    },
    onError: (error: Error) => {
      toast.error(errorMessage(error));
    },
  });

  const assignSiteMutation = useMutation({
    mutationFn: ({
      userId,
      siteId,
      role,
    }: {
      userId: string;
      siteId: string;
      role: string;
    }) => api.post(`/admin/users/${userId}/sites`, { site_id: siteId, role }),
    onSuccess: () => {
      if (selectedUser?.id) {
        queryClient.invalidateQueries({
          queryKey: ['user-site-roles', selectedUser.id],
        });
      }
      setSiteAssignmentId('');
      toast.success(t('toasts.siteAccessUpdated'));
    },
    onError: (error: Error) => {
      toast.error(errorMessage(error));
    },
  });

  const handleRoleChange = (userId: string, newRole: string) => {
    updateUserMutation.mutate({ id: userId, data: { role: newRole } });
  };

  const handleToggleActive = (user: User) => {
    updateUserMutation.mutate({
      id: user.id,
      data: { is_active: !user.is_active },
    });
  };

  const handleApprove = (userId: string) => {
    approveUserMutation.mutate(userId);
  };

  const handleDelete = async (user: User) => {
    const confirmed = await confirmDelete({
      title: t('delete.title', { email: user.email }),
      description: t('delete.description'),
    });
    if (confirmed) deleteUserMutation.mutate(user.id);
  };

  const handleResetTwoFactor = async (user: User) => {
    const confirmed = await confirmDelete({
      title: t('resetTwoFactor.title', { email: user.email }),
      description: t('resetTwoFactor.description'),
      confirmLabel: t('resetTwoFactor.confirm'),
    });
    if (confirmed) resetTwoFactorMutation.mutate(user.id);
  };

  const handleCreateUser = () => {
    if (createForm.role !== 'super_admin' && !createForm.site_id) {
      toast.error(t('create.siteRequired'));
      return;
    }

    createUserMutation.mutate({
      name: createForm.name.trim(),
      email: createForm.email.trim(),
      password: createForm.password || undefined,
      role: createForm.role,
      site_id: createForm.site_id,
    });
  };

  const users = data?.data || [];
  const totalPages = data?.total_pages || 1;
  const invitationsAvailable = data?.invitations_available ?? false;
  const assignedSiteIds = new Set(
    userSiteRoles.map((siteRole) => siteRole.site_id),
  );
  const availableSites = sites.filter((site) => !assignedSiteIds.has(site.id));

  const handleAssignSite = () => {
    if (!selectedUser || !siteAssignmentId) {
      toast.error(t('details.siteRequired'));
      return;
    }

    assignSiteMutation.mutate({
      userId: selectedUser.id,
      siteId: siteAssignmentId,
      role: selectedUser.role === 'super_admin' ? 'admin' : selectedUser.role,
    });
  };

  return (
    <Page>
      <PageHeader>
        <PageHeading>
          <PageTitle>{t('title')}</PageTitle>
          <PageDescription>{t('description')}</PageDescription>
        </PageHeading>
        <PageActions>
          <Button onClick={() => setShowCreateDialog(true)}>
            <Plus className="h-4 w-4" />
            {t('new')}
          </Button>
        </PageActions>
      </PageHeader>

      <div className="flex flex-col sm:flex-row gap-3">
        <div className="relative flex-1 max-w-xs">
          <MagnifyingGlass className="absolute left-2.5 top-2.5 h-4 w-4 text-muted-foreground" />
          <Input
            placeholder={t('search')}
            value={search}
            onChange={(e) => {
              setSearch(e.target.value);
              setPage(1);
            }}
            className="pl-8 h-9"
          />
        </div>
        <Select
          value={roleFilter}
          onValueChange={(value) => {
            setRoleFilter(value);
            setPage(1);
          }}
        >
          <SelectTrigger className="w-[150px] h-9">
            <SelectValue placeholder={t('filters.allRoles')} />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{t('filters.allRoles')}</SelectItem>
            {roleOptions.map((option) => (
              <SelectItem key={option.key} value={option.key}>
                {option.label}
              </SelectItem>
            ))}
          </SelectContent>
        </Select>
        <Select
          value={statusFilter}
          onValueChange={(value) => {
            setStatusFilter(value);
            setPage(1);
          }}
        >
          <SelectTrigger className="w-[150px] h-9">
            <SelectValue placeholder={t('filters.allStatuses')} />
          </SelectTrigger>
          <SelectContent>
            <SelectItem value="all">{t('filters.allStatuses')}</SelectItem>
            <SelectItem value="active">{t('status.active')}</SelectItem>
            <SelectItem value="pending">{t('status.pending')}</SelectItem>
            <SelectItem value="disabled">{t('status.disabled')}</SelectItem>
          </SelectContent>
        </Select>
      </div>

      <DataTableFrame>
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>{t('columns.user')}</TableHead>
              <TableHead>{t('columns.role')}</TableHead>
              <TableHead>{t('columns.status')}</TableHead>
              <TableHead>{t('columns.created')}</TableHead>
              <TableHead className="text-right">
                {t('common:table.actions')}
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {isLoading ? (
              <TableRow>
                <TableCell colSpan={5} className="text-center py-8">
                  {t('common:loading')}
                </TableCell>
              </TableRow>
            ) : users.length === 0 ? (
              <TableRow>
                <TableCell
                  colSpan={5}
                  className="text-center py-8 text-muted-foreground"
                >
                  {t('empty')}
                </TableCell>
              </TableRow>
            ) : (
              users.map((user) => (
                <TableRow key={user.id}>
                  <TableCell>
                    <div className="flex items-center gap-3">
                      <div className="h-8 w-8 rounded-full bg-muted flex items-center justify-center text-sm font-medium">
                        {user.name?.charAt(0).toUpperCase() ||
                          user.email.charAt(0).toUpperCase()}
                      </div>
                      <div>
                        <p className="font-medium">
                          {user.name || t('noName')}
                        </p>
                        <p className="text-sm text-muted-foreground">
                          {user.email}
                        </p>
                      </div>
                    </div>
                  </TableCell>
                  <TableCell>
                    <Badge>{roleLabel(user.role)}</Badge>
                  </TableCell>
                  <TableCell>
                    <div className="flex gap-1">
                      <UserStatusBadges user={user} />
                    </div>
                  </TableCell>
                  <TableCell className="text-muted-foreground">
                    {formatDate(user.created_at)}
                  </TableCell>
                  <TableCell className="text-right">
                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <RowMenuButton
                          label={t('actionsFor', {
                            name: user.name || user.email,
                          })}
                        />
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        <DropdownMenuItem
                          onClick={() => {
                            setSelectedUser(user);
                            setSiteAssignmentId('');
                            setShowUserDialog(true);
                          }}
                        >
                          <Eye className="h-4 w-4" />
                          {t('actions.view')}
                        </DropdownMenuItem>
                        {!user.is_approved && (
                          <DropdownMenuItem
                            onClick={() => handleApprove(user.id)}
                          >
                            <UserCircleCheck className="h-4 w-4" />
                            {t('actions.approve')}
                          </DropdownMenuItem>
                        )}
                        {invitationsAvailable &&
                          user.must_change_password &&
                          user.is_active &&
                          user.is_approved && (
                            <DropdownMenuItem
                              onClick={() =>
                                sendInvitationMutation.mutate(user)
                              }
                              disabled={sendInvitationMutation.isPending}
                            >
                              <EnvelopeSimple className="h-4 w-4" />
                              {t('actions.sendInvitation')}
                            </DropdownMenuItem>
                          )}
                        <DropdownMenuItem
                          onClick={() => handleToggleActive(user)}
                        >
                          {user.is_active ? (
                            <>
                              <UserCircleMinus className="h-4 w-4" />
                              {t('actions.disable')}
                            </>
                          ) : (
                            <>
                              <UserCircleCheck className="h-4 w-4" />
                              {t('actions.enable')}
                            </>
                          )}
                        </DropdownMenuItem>
                        {currentUser?.role === 'super_admin' &&
                          user.two_factor_enabled &&
                          user.id !== currentUser.id && (
                            <DropdownMenuItem
                              onClick={() => handleResetTwoFactor(user)}
                            >
                              <ShieldSlash className="h-4 w-4" />
                              {t('actions.resetTwoFactor')}
                            </DropdownMenuItem>
                          )}
                        <DropdownMenuSeparator />
                        <DropdownMenuItem
                          onClick={() => handleDelete(user)}
                          className="text-destructive"
                          disabled={user.id === currentUser?.id}
                        >
                          <Trash className="h-4 w-4" />
                          {t('common:actions.delete')}
                        </DropdownMenuItem>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </TableCell>
                </TableRow>
              ))
            )}
          </TableBody>
        </Table>
      </DataTableFrame>

      {totalPages > 1 && (
        <div className="flex justify-center gap-2">
          <Button
            variant="outline"
            size="sm"
            onClick={() => setPage((p) => Math.max(1, p - 1))}
            disabled={page === 1}
          >
            {t('common:actions.previous')}
          </Button>
          <span className="flex items-center px-3 text-sm">
            {t('pageOf', { page, total: totalPages })}
          </span>
          <Button
            variant="outline"
            size="sm"
            onClick={() => setPage((p) => Math.min(totalPages, p + 1))}
            disabled={page === totalPages}
          >
            {t('common:actions.next')}
          </Button>
        </div>
      )}

      <Dialog open={showUserDialog} onOpenChange={setShowUserDialog}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('details.title')}</DialogTitle>
            <DialogDescription>{t('details.description')}</DialogDescription>
          </DialogHeader>
          {selectedUser && (
            <div className="space-y-4 py-4">
              <div className="grid grid-cols-2 gap-4">
                <div>
                  <div className="text-sm font-medium">{t('fields.name')}</div>
                  <p className="text-sm text-muted-foreground">
                    {selectedUser.name || '-'}
                  </p>
                </div>
                <div>
                  <div className="text-sm font-medium">{t('fields.email')}</div>
                  <p className="text-sm text-muted-foreground">
                    {selectedUser.email}
                  </p>
                </div>
                <div>
                  <div id="user-role-label" className="text-sm font-medium">
                    {t('columns.role')}
                  </div>
                  <Select
                    value={selectedUser.role}
                    onValueChange={(value) => {
                      handleRoleChange(selectedUser.id, value);
                      setSelectedUser({ ...selectedUser, role: value });
                    }}
                    disabled={selectedUser.id === currentUser?.id}
                  >
                    <SelectTrigger aria-labelledby="user-role-label">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      {roleOptions.map((option) => (
                        <SelectItem key={option.key} value={option.key}>
                          {option.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </div>
                <div>
                  <div className="text-sm font-medium">
                    {t('columns.created')}
                  </div>
                  <p className="text-sm text-muted-foreground">
                    {formatDateTime(selectedUser.created_at)}
                  </p>
                </div>
                <div>
                  <div className="text-sm font-medium">
                    {t('details.lastLogin')}
                  </div>
                  <p className="text-sm text-muted-foreground">
                    {formatDateTime(
                      selectedUser.last_login_at,
                      t('details.never'),
                    )}
                  </p>
                </div>
                <div>
                  <div className="text-sm font-medium">
                    {t('columns.status')}
                  </div>
                  <div className="flex gap-1 mt-1">
                    <UserStatusBadges user={selectedUser} />
                    {selectedUser.two_factor_enabled && (
                      <Badge variant="outline">{t('details.twoFactor')}</Badge>
                    )}
                  </div>
                </div>
              </div>
              {selectedUser.role !== 'super_admin' && (
                <div className="space-y-3 rounded-lg border p-4">
                  <div>
                    <Label>{t('details.siteAccess')}</Label>
                    <p className="text-sm text-muted-foreground">
                      {t('details.siteAccessHint')}
                    </p>
                  </div>
                  {userSiteRoles.length > 0 ? (
                    <div className="flex flex-wrap gap-2">
                      {userSiteRoles.map((siteRole) => {
                        const siteName =
                          sites.find((site) => site.id === siteRole.site_id)
                            ?.name || siteRole.site_id;

                        return <Badge key={siteRole.id}>{siteName}</Badge>;
                      })}
                    </div>
                  ) : (
                    <p className="text-sm text-muted-foreground">
                      {t('details.noSites')}
                    </p>
                  )}
                  {availableSites.length > 0 ? (
                    <div className="flex flex-col gap-2 sm:flex-row">
                      <Select
                        value={siteAssignmentId || undefined}
                        onValueChange={setSiteAssignmentId}
                      >
                        <SelectTrigger>
                          <SelectValue placeholder={t('details.selectSite')} />
                        </SelectTrigger>
                        <SelectContent>
                          {availableSites.map((site) => (
                            <SelectItem key={site.id} value={site.id}>
                              {site.name}
                            </SelectItem>
                          ))}
                        </SelectContent>
                      </Select>
                      <Button
                        type="button"
                        onClick={handleAssignSite}
                        disabled={assignSiteMutation.isPending}
                      >
                        {assignSiteMutation.isPending
                          ? t('details.assigning')
                          : t('details.assign')}
                      </Button>
                    </div>
                  ) : (
                    <p className="text-sm text-muted-foreground">
                      {t('details.allAssigned')}
                    </p>
                  )}
                </div>
              )}
            </div>
          )}
          <DialogFooter>
            <Button variant="outline" onClick={() => setShowUserDialog(false)}>
              {t('common:actions.close')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      <Dialog open={showCreateDialog} onOpenChange={setShowCreateDialog}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>{t('new')}</DialogTitle>
            <DialogDescription>
              {invitationsAvailable
                ? t('create.invitationDescription')
                : t('create.description')}
            </DialogDescription>
          </DialogHeader>
          <div className="space-y-4 py-4">
            <div className="space-y-2">
              <Label htmlFor="create-user-name">{t('fields.name')}</Label>
              <Input
                id="create-user-name"
                value={createForm.name}
                onChange={(event) =>
                  setCreateForm({ ...createForm, name: event.target.value })
                }
                placeholder={t('create.namePlaceholder')}
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="create-user-email">{t('fields.email')}</Label>
              <Input
                id="create-user-email"
                type="email"
                value={createForm.email}
                onChange={(event) =>
                  setCreateForm({ ...createForm, email: event.target.value })
                }
                placeholder={t('create.emailPlaceholder')}
              />
            </div>
            <div className="space-y-2">
              <Label htmlFor="create-user-password">
                {invitationsAvailable
                  ? t('create.passwordOptional')
                  : t('create.password')}
              </Label>
              <PasswordInput
                id="create-user-password"
                toggleLabel={t('create.passwordToggle')}
                value={createForm.password}
                onChange={(event) =>
                  setCreateForm({
                    ...createForm,
                    password: event.target.value,
                  })
                }
                placeholder={t('create.passwordPlaceholder', {
                  count: PASSWORD_MIN_LENGTH,
                })}
                aria-describedby={
                  invitationsAvailable ? 'create-user-password-hint' : undefined
                }
              />
              {invitationsAvailable && (
                <p
                  id="create-user-password-hint"
                  className="text-sm text-muted-foreground"
                >
                  {t('create.passwordOptionalHint')}
                </p>
              )}
            </div>
            <div className="space-y-2">
              <Label htmlFor="create-user-role">{t('columns.role')}</Label>
              <Select
                value={createForm.role}
                onValueChange={(value) =>
                  setCreateForm({
                    ...createForm,
                    role: value,
                    site_id: value === 'super_admin' ? '' : createForm.site_id,
                  })
                }
              >
                <SelectTrigger id="create-user-role">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  {roleOptions.map((option) => (
                    <SelectItem key={option.key} value={option.key}>
                      {option.label}
                    </SelectItem>
                  ))}
                </SelectContent>
              </Select>
            </div>
            {createForm.role !== 'super_admin' && (
              <div className="space-y-2">
                <Label htmlFor="create-user-site">{t('create.site')}</Label>
                <Select
                  value={createForm.site_id || undefined}
                  onValueChange={(value) =>
                    setCreateForm({ ...createForm, site_id: value })
                  }
                >
                  <SelectTrigger id="create-user-site">
                    <SelectValue placeholder={t('create.selectSite')} />
                  </SelectTrigger>
                  <SelectContent>
                    {sites.map((site) => (
                      <SelectItem key={site.id} value={site.id}>
                        {site.name}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
                {sites.length === 0 && (
                  <p className="text-sm text-muted-foreground">
                    {t('create.noSites')}
                  </p>
                )}
              </div>
            )}
          </div>
          <DialogFooter>
            <Button
              variant="outline"
              onClick={() => setShowCreateDialog(false)}
              disabled={createUserMutation.isPending}
            >
              {t('common:actions.cancel')}
            </Button>
            <Button
              onClick={handleCreateUser}
              disabled={
                createUserMutation.isPending ||
                (createForm.role !== 'super_admin' && sites.length === 0)
              }
            >
              {createUserMutation.isPending
                ? t('create.creating')
                : t('create.submit')}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      {confirmDeleteDialog}
    </Page>
  );
}

function UserStatusBadges({ user }: { user: User }) {
  const { t } = useTranslation('users');
  return (
    <>
      {!user.is_verified && (
        <StatusBadge tone="warning">{t('status.unverified')}</StatusBadge>
      )}
      {!user.is_approved && (
        <StatusBadge tone="warning">{t('status.pending')}</StatusBadge>
      )}
      {!user.is_active && (
        <StatusBadge tone="danger">{t('status.disabled')}</StatusBadge>
      )}
      {user.is_active && user.is_approved && (
        <StatusBadge tone="success">{t('status.active')}</StatusBadge>
      )}
      {user.must_change_password && (
        <StatusBadge>{t('status.passwordChange')}</StatusBadge>
      )}
    </>
  );
}
