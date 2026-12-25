import type { User } from './auth';

export function hasPermission(
  user: Pick<User, 'permissions' | 'role'> | null | undefined,
  permission: string,
): boolean {
  if (!user) return false;
  if (user.role === 'super_admin') return true;
  return user.permissions?.includes(permission) ?? false;
}

export function hasAnyPermission(
  user: Pick<User, 'permissions' | 'role'> | null | undefined,
  ...permissions: string[]
): boolean {
  if (!user || permissions.length === 0) return false;
  if (user.role === 'super_admin') return true;
  return permissions.some(
    (permission) => user.permissions?.includes(permission) ?? false,
  );
}
