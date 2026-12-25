import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useAuth } from '@/contexts/AuthContext';
import { type AuthorOption, adminUrl, api, withQuery } from '@/lib/api';

export function useAuthors(
  siteId: string,
  params: { search?: string; limit?: number },
) {
  const { isAuthenticated } = useAuth();
  return useQuery({
    queryKey: ['authors', siteId, params],
    queryFn: ({ signal }) =>
      api.getPaginated<AuthorOption>(
        withQuery(adminUrl(siteId, '/authors'), {
          search: params.search || undefined,
          limit: params.limit,
        }),
        { signal },
      ),
    enabled: Boolean(siteId) && isAuthenticated,
    placeholderData: keepPreviousData,
  });
}
