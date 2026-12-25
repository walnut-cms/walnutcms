import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { type APIKey, type APIKeyWithSecret, api } from '@/lib/api';
import { queryKeys } from '@/lib/queryKeys';
import { invalidateTypeEntries } from './useContent';

const keysPath = (siteId: string) =>
  `/admin/sites-management/${siteId}/api-keys`;

export function useSiteAPIKeys(siteId: string) {
  return useQuery({
    queryKey: queryKeys.siteAPIKeys(siteId),
    queryFn: () => api.get<APIKey[]>(keysPath(siteId)),
    enabled: Boolean(siteId),
  });
}

/** Keys that still open the API: not revoked and not expired. */
export function countActiveKeys(keys: readonly APIKey[]) {
  return keys.filter((key) => key.is_active && !key.revoked_at).length;
}

/**
 * Creates, revokes and deletes a site's API keys. Creating a key also
 * refreshes the site, because the server may switch it to require keys.
 */
export function useSiteAPIKeyMutations(siteId: string) {
  const queryClient = useQueryClient();
  const refreshKeys = () => {
    // Previewing an entry needs an active key.
    invalidateTypeEntries(queryClient, siteId);
    return queryClient.invalidateQueries({
      queryKey: queryKeys.siteAPIKeys(siteId),
    });
  };

  const create = useMutation({
    mutationFn: (input: { name: string; expires_at?: string }) =>
      api.post<APIKeyWithSecret>(keysPath(siteId), input),
    onSuccess: () =>
      Promise.all([
        refreshKeys(),
        queryClient.invalidateQueries({ queryKey: queryKeys.site(siteId) }),
      ]),
  });

  const revoke = useMutation({
    mutationFn: (keyId: string) =>
      api.post(`${keysPath(siteId)}/${keyId}/revoke`, {}),
    onSuccess: refreshKeys,
  });

  const remove = useMutation({
    mutationFn: (keyId: string) => api.delete(`${keysPath(siteId)}/${keyId}`),
    onSuccess: refreshKeys,
  });

  return { create, revoke, remove };
}
