export interface Role {
  id: string;
  key: string;
  name: string;
  description: string;
  is_system: boolean;
  permissions: string[];
  member_count: number;
}

export interface PermissionInfo {
  key: string;
  label: string;
}

export interface PermissionGroup {
  resource: string;
  permissions: PermissionInfo[];
}

export interface RolesResponse {
  roles: Role[];
  permission_catalog: PermissionGroup[];
}

export interface User {
  id: string;
  email: string;
  name: string;
  avatar_url?: string;
  bio?: string;
  role: string;
  is_verified: boolean;
  is_approved: boolean;
  is_active: boolean;
  must_change_password?: boolean;
  two_factor_enabled?: boolean;
  two_factor_required?: boolean;
  permissions?: string[];
  /** Dashboard language of this user. */
  ui_locale?: string;
  last_login_at?: string;
  created_at: string;
  updated_at: string;
}

export interface UserSiteRole {
  id: string;
  user_id: string;
  site_id: string;
  role: string;
  created_at: string;
}

export interface APIKey {
  id: string;
  name: string;
  key_prefix: string;
  expires_at: string | null;
  revoked_at: string | null;
  last_used_at: string | null;
  created_at: string;
  is_active: boolean;
}

export interface APIKeyWithSecret extends APIKey {
  key: string;
}

export interface UserSession {
  id: string;
  device_name: string;
  ip_address?: string;
  last_seen_at: string;
  expires_at: string;
  created_at: string;
  is_current: boolean;
}
