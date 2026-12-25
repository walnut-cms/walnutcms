import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { create } from 'zustand';
import { persist } from 'zustand/middleware';
import { useAuth } from '@/contexts/AuthContext';
import {
  api,
  type Site,
  type SiteSummary,
  type UpdateSiteInput,
} from '@/lib/api';
import { queryKeys } from '@/lib/queryKeys';
import { invalidateTypeEntries } from './useContent';

interface SiteStore {
  currentSiteId: string;
  setCurrentSiteId: (id: string) => void;
}

const useSiteStoreInternal = create<SiteStore>()(
  persist(
    (set) => ({
      currentSiteId: '',
      setCurrentSiteId: (id: string) => set({ currentSiteId: id }),
    }),
    {
      name: 'cms-selected-site',
    },
  ),
);

export function useSites() {
  const { isAuthenticated } = useAuth();

  return useQuery({
    queryKey: queryKeys.sites,
    queryFn: async () => {
      const sites = await api.get<SiteSummary[]>('/admin/sites');
      const { currentSiteId: storedSiteId, setCurrentSiteId } =
        useSiteStoreInternal.getState();

      if (sites.length === 0) {
        if (storedSiteId) {
          setCurrentSiteId('');
        }
        return sites;
      }

      // Only auto-select if no stored site or stored site no longer exists
      const storedSiteExists = sites.some((s) => s.id === storedSiteId);
      if (!storedSiteId || !storedSiteExists) {
        setCurrentSiteId(sites[0].id);
      }

      return sites;
    },
    enabled: isAuthenticated,
  });
}

export function useSiteStore() {
  return useSiteStoreInternal((state) => state.currentSiteId);
}

export function useSetSiteStore() {
  return useSiteStoreInternal((state) => state.setCurrentSiteId);
}

export function useSite(siteId: string | undefined) {
  return useQuery({
    queryKey: queryKeys.site(siteId),
    queryFn: () => api.get<Site>(`/admin/sites-management/${siteId}`),
    enabled: Boolean(siteId),
  });
}

/** The persisted site selection resolved against the user's site list;
 * `site` is undefined until sites load or when the selection is stale. */
export function useSelectedSite() {
  const siteId = useSiteStore();
  const query = useSites();
  const site = query.data?.find((candidate) => candidate.id === siteId);
  return { siteId, site, sites: query.data ?? [], isLoading: query.isLoading };
}

export function useUpdateSite() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      siteId,
      input,
    }: {
      siteId: string;
      input: UpdateSiteInput;
    }) => api.put<Site>(`/admin/sites-management/${siteId}`, input),
    onSuccess: (site, { siteId }) => {
      // The response is the full saved record, so forms show it at once.
      queryClient.setQueryData(queryKeys.site(siteId), site);
      // The preview URL and API access decide whether entries can be previewed.
      invalidateTypeEntries(queryClient, siteId);
      return queryClient.invalidateQueries({ queryKey: queryKeys.sites });
    },
  });
}

/** Deletes an empty site. The server refuses a site that still has data. */
export function useDeleteSite() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (siteId: string) =>
      api.delete(`/admin/sites-management/${siteId}`),
    onSuccess: (_data, siteId) => {
      queryClient.removeQueries({ queryKey: queryKeys.site(siteId) });
      return queryClient.invalidateQueries({ queryKey: queryKeys.sites });
    },
  });
}
