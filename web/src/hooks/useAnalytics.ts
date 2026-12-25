import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useAuth } from '@/contexts/AuthContext';
import {
  type AnalyticsRange,
  adminUrl,
  api,
  type SiteAnalytics,
  withQuery,
} from '@/lib/api';
import { queryKeys } from '@/lib/queryKeys';

const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone;

export function useSiteAnalytics(
  siteId: string,
  range: AnalyticsRange,
  options?: { enabled?: boolean },
) {
  const { isAuthenticated } = useAuth();
  return useQuery({
    queryKey: queryKeys.analytics(siteId, range),
    queryFn: ({ signal }) =>
      api.get<SiteAnalytics>(
        withQuery(adminUrl(siteId, '/analytics'), { range, tz: timezone }),
        { signal },
      ),
    enabled: Boolean(siteId) && isAuthenticated && options?.enabled !== false,
    // The server caches for a minute; refetching sooner cannot show new data.
    staleTime: 60_000,
    placeholderData: keepPreviousData,
  });
}
