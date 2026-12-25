import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useAuth } from '@/contexts/AuthContext';
import { type AssetFolder, adminUrl, api } from '@/lib/api';
import { invalidateAssetQueries } from './useAssets';

const folderKey = ['asset-folders'] as const;

export function useFolders(siteId: string, options?: { enabled?: boolean }) {
  const { isAuthenticated } = useAuth();

  return useQuery({
    queryKey: [...folderKey, siteId],
    queryFn: () => api.get<AssetFolder[]>(adminUrl(siteId, '/assets/folders')),
    enabled: !!siteId && isAuthenticated && options?.enabled !== false,
  });
}

export function useCreateFolder() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      siteId,
      name,
      parentId,
    }: {
      siteId: string;
      name: string;
      parentId?: string | null;
    }) =>
      api.post<AssetFolder>(adminUrl(siteId, '/assets/folders'), {
        name,
        parent_id: parentId ?? null,
      }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: folderKey });
    },
  });
}

export function useRenameFolder() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      siteId,
      id,
      name,
    }: {
      siteId: string;
      id: string;
      name: string;
    }) =>
      api.put<AssetFolder>(adminUrl(siteId, `/assets/folders/${id}`), { name }),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: folderKey });
    },
  });
}

export function useDeleteFolder() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ siteId, id }: { siteId: string; id: string }) =>
      api.delete(adminUrl(siteId, `/assets/folders/${id}`)),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: folderKey });
      invalidateAssetQueries(queryClient);
    },
  });
}
