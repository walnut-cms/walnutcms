import {
  keepPreviousData,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { useAuth } from '@/contexts/AuthContext';
import {
  adminUrl,
  api,
  type TaxonomyDefinition,
  type TaxonomyTerm,
  withQuery,
} from '@/lib/api';
import { queryKeys } from '@/lib/queryKeys';

type Payload = Record<string, unknown>;

export function useTaxonomies(siteId: string) {
  const { isAuthenticated } = useAuth();

  return useQuery({
    queryKey: queryKeys.taxonomies(siteId),
    queryFn: () =>
      api.get<TaxonomyDefinition[]>(adminUrl(siteId, '/taxonomies')),
    enabled: Boolean(siteId) && isAuthenticated,
  });
}

type TaxonomyTermsParams = {
  search?: string;
  /** Comma-separated term IDs to look up. */
  ids?: string;
  limit: number;
  offset?: number;
};

/** One page of a taxonomy's terms. An import can leave it with thousands. */
export function useTaxonomyTerms(
  siteId: string,
  taxonomyKey: string,
  params: TaxonomyTermsParams,
  options?: { enabled?: boolean },
) {
  const { isAuthenticated } = useAuth();

  return useQuery({
    queryKey: [...queryKeys.taxonomyTerms(siteId, taxonomyKey), params],
    queryFn: ({ signal }) =>
      api.getPaginated<TaxonomyTerm>(
        withQuery(adminUrl(siteId, `/taxonomies/${taxonomyKey}/terms`), params),
        { signal },
      ),
    enabled:
      Boolean(siteId) &&
      Boolean(taxonomyKey) &&
      isAuthenticated &&
      options?.enabled !== false,
    placeholderData: keepPreviousData,
  });
}

/** The most terms the API returns at once. */
const MAX_TERMS = 100;

/** Looks up terms that are only known by ID, such as a parent term. */
export function useTermsById(
  siteId: string,
  taxonomyKey: string,
  termIds: string[],
) {
  return useTaxonomyTerms(
    siteId,
    taxonomyKey,
    { ids: termIds.slice(0, MAX_TERMS).join(','), limit: MAX_TERMS },
    { enabled: termIds.length > 0 },
  );
}

export function useCreateTaxonomy() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({ siteId, payload }: { siteId: string; payload: Payload }) =>
      api.post<TaxonomyDefinition>(adminUrl(siteId, '/taxonomies'), payload),
    onSuccess: (_, { siteId }) => {
      queryClient.invalidateQueries({
        queryKey: queryKeys.taxonomies(siteId),
      });
    },
  });
}

export function useUpdateTaxonomy() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({
      siteId,
      taxonomyKey,
      payload,
    }: {
      siteId: string;
      taxonomyKey: string;
      payload: Payload;
    }) =>
      api.put<TaxonomyDefinition>(
        adminUrl(siteId, `/taxonomies/${taxonomyKey}`),
        payload,
      ),
    onSuccess: (_, { siteId }) => {
      queryClient.invalidateQueries({
        queryKey: queryKeys.taxonomies(siteId),
      });
    },
  });
}

export function useDeleteTaxonomy() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({
      siteId,
      taxonomyKey,
    }: {
      siteId: string;
      taxonomyKey: string;
    }) => api.delete(adminUrl(siteId, `/taxonomies/${taxonomyKey}`)),
    onSuccess: (_, { siteId }) => {
      queryClient.invalidateQueries({
        queryKey: queryKeys.taxonomies(siteId),
      });
    },
  });
}

export function useCreateTaxonomyTerm() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({
      siteId,
      taxonomyKey,
      payload,
    }: {
      siteId: string;
      taxonomyKey: string;
      payload: Payload;
    }) =>
      api.post<TaxonomyTerm>(
        adminUrl(siteId, `/taxonomies/${taxonomyKey}/terms`),
        payload,
      ),
    onSuccess: (_, { siteId, taxonomyKey }) => {
      queryClient.invalidateQueries({
        queryKey: queryKeys.taxonomyTerms(siteId, taxonomyKey),
      });
      queryClient.invalidateQueries({
        queryKey: queryKeys.taxonomies(siteId),
      });
    },
  });
}

export function useUpdateTaxonomyTerm() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({
      siteId,
      taxonomyKey,
      termId,
      payload,
    }: {
      siteId: string;
      taxonomyKey: string;
      termId: string;
      payload: Payload;
    }) =>
      api.put<TaxonomyTerm>(
        adminUrl(siteId, `/taxonomies/${taxonomyKey}/terms/${termId}`),
        payload,
      ),
    onSuccess: (_, { siteId, taxonomyKey }) => {
      queryClient.invalidateQueries({
        queryKey: queryKeys.taxonomyTerms(siteId, taxonomyKey),
      });
    },
  });
}

export function useDeleteTaxonomyTerm() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({
      siteId,
      taxonomyKey,
      termId,
    }: {
      siteId: string;
      taxonomyKey: string;
      termId: string;
    }) =>
      api.delete(
        adminUrl(siteId, `/taxonomies/${taxonomyKey}/terms/${termId}`),
      ),
    onSuccess: (_, { siteId, taxonomyKey }) => {
      queryClient.invalidateQueries({
        queryKey: queryKeys.taxonomyTerms(siteId, taxonomyKey),
      });
      queryClient.invalidateQueries({
        queryKey: queryKeys.taxonomies(siteId),
      });
    },
  });
}
