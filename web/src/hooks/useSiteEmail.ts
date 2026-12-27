import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, type EmailTestResult, type SiteEmailSettings } from '@/lib/api';
import { queryKeys } from '@/lib/queryKeys';
import { EMAIL_PLUGIN_ID } from './usePlugins';

const siteEmailPath = (siteId: string) =>
  `/admin/sites-management/${siteId}/email`;

export function useSiteEmail(siteId: string) {
  return useQuery({
    queryKey: [...queryKeys.siteEmail, siteId],
    queryFn: () => api.get<SiteEmailSettings>(siteEmailPath(siteId)),
  });
}

export function useUpdateSiteEmail(siteId: string) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: { use_own: boolean } & Record<string, unknown>) =>
      api.put<SiteEmailSettings>(siteEmailPath(siteId), input),
    onSuccess: (settings) => {
      queryClient.setQueryData([...queryKeys.siteEmail, siteId], settings);
      void queryClient.invalidateQueries({
        queryKey: queryKeys.formEmailOptions,
      });
      // The plugin page lists the sites with their own setup.
      void queryClient.invalidateQueries({
        queryKey: queryKeys.plugin(EMAIL_PLUGIN_ID),
      });
    },
  });
}

/** Sends a test through the saved setup to the signed-in user. */
export function useTestSiteEmail(siteId: string) {
  return useMutation({
    mutationFn: () =>
      api.post<EmailTestResult>(`${siteEmailPath(siteId)}/test`),
  });
}
