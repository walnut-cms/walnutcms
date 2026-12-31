import { type UseQueryOptions, useQuery } from '@tanstack/react-query';
import { useAuth } from '@/contexts/AuthContext';
import { api, type SystemUpdateStatus } from '@/lib/api';
import { queryKeys } from '@/lib/queryKeys';

const AVAILABLE_UPDATE_REFRESH = 30 * 60 * 1000;

/** The release controller's status. Only super admins can read it. */
export function useSystemUpdate(
  options?: Pick<
    UseQueryOptions<SystemUpdateStatus>,
    'enabled' | 'refetchInterval'
  >,
) {
  return useQuery({
    queryKey: queryKeys.systemUpdate,
    queryFn: () => api.get<SystemUpdateStatus>('/admin/system/update'),
    ...options,
  });
}

/** The version of a newer release this user can install, if there is one. */
export function useAvailableUpdate() {
  const { user } = useAuth();
  const { data: status } = useSystemUpdate({
    enabled: user?.role === 'super_admin',
    refetchInterval: AVAILABLE_UPDATE_REFRESH,
  });
  return status?.supported && status.update_available
    ? status.latest_version
    : undefined;
}
