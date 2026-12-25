import {
  hashKey,
  keepPreviousData,
  type QueryClient,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { useAuth } from '@/contexts/AuthContext';
import {
  adminUrl,
  api,
  type ContentEntry,
  type ContentEntryDetail,
  type ContentType,
  type ContentVersionSummary,
  type VersionComparison,
  withQuery,
} from '@/lib/api';
import { queryKeys } from '@/lib/queryKeys';

interface ContentEntriesParams {
  siteId: string;
  typeKey: string;
  /** A site language, or `all`; omitted means the site default. */
  locale?: string;
  stage?: string;
  search?: string;
  sort?: string;
  author?: string;
  limit?: number;
  offset?: number;
}

interface EntryRef {
  siteId: string;
  typeKey: string;
  entryId: string;
}

type Payload = Record<string, unknown>;

const entryKey = ({ siteId, typeKey, entryId }: EntryRef) =>
  queryKeys.contentEntry(siteId, typeKey, entryId);

const entryPath = ({ siteId, typeKey, entryId }: EntryRef, suffix = '') =>
  adminUrl(siteId, `/content/${typeKey}/${entryId}${suffix}`);

export function useContentTypes(siteId: string) {
  const { isAuthenticated } = useAuth();

  return useQuery({
    queryKey: queryKeys.contentTypes(siteId),
    queryFn: ({ signal }) =>
      api.get<ContentType[]>(adminUrl(siteId, '/content-types'), { signal }),
    enabled: Boolean(siteId) && isAuthenticated,
  });
}

export function useContentType(siteId: string, typeKey: string) {
  const { isAuthenticated } = useAuth();

  return useQuery({
    queryKey: ['content-type', siteId, typeKey],
    queryFn: ({ signal }) =>
      api.get<ContentType>(adminUrl(siteId, `/content-types/${typeKey}`), {
        signal,
      }),
    enabled: Boolean(siteId) && Boolean(typeKey) && isAuthenticated,
  });
}

export function useCreateContentType() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({ siteId, payload }: { siteId: string; payload: Payload }) =>
      api.post<ContentType>(adminUrl(siteId, '/content-types'), payload),
    onSuccess: (_, { siteId }) => {
      invalidateContentSummaries(queryClient, siteId);
      queryClient.invalidateQueries({
        queryKey: queryKeys.contentTypes(siteId),
      });
      queryClient.invalidateQueries({ queryKey: queryKeys.workflows(siteId) });
      queryClient.invalidateQueries({
        queryKey: queryKeys.taxonomies(siteId),
      });
    },
  });
}

export function useUpdateContentType() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({
      siteId,
      typeKey,
      payload,
    }: {
      siteId: string;
      typeKey: string;
      payload: Payload;
    }) =>
      api.put<ContentType>(
        adminUrl(siteId, `/content-types/${typeKey}`),
        payload,
      ),
    onSuccess: (_, { siteId, typeKey }) => {
      invalidateContentSummaries(queryClient, siteId);
      queryClient.invalidateQueries({
        queryKey: queryKeys.contentTypes(siteId),
      });
      queryClient.invalidateQueries({
        queryKey: ['content-type', siteId, typeKey],
      });
      invalidateTypeEntries(queryClient, siteId, typeKey);
    },
  });
}

export function useDeleteContentType() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({ siteId, typeKey }: { siteId: string; typeKey: string }) =>
      api.delete(adminUrl(siteId, `/content-types/${typeKey}`)),
    onSuccess: (_, { siteId }) => {
      invalidateContentSummaries(queryClient, siteId);
      queryClient.invalidateQueries({
        queryKey: queryKeys.contentTypes(siteId),
      });
    },
  });
}

export function useContentEntries(
  params: ContentEntriesParams,
  options?: { enabled?: boolean },
) {
  const { isAuthenticated } = useAuth();
  const { siteId, typeKey, ...filters } = params;

  return useQuery({
    queryKey: ['content-entries', params],
    queryFn: ({ signal }) =>
      api.getPaginated<ContentEntry>(
        withQuery(adminUrl(siteId, `/content/${typeKey}`), filters),
        { signal },
      ),
    enabled:
      Boolean(siteId) &&
      Boolean(typeKey) &&
      isAuthenticated &&
      options?.enabled !== false,
    placeholderData: keepPreviousData,
  });
}

export function useContentEntry(
  siteId: string,
  typeKey: string,
  entryId: string,
  options?: { enabled?: boolean },
) {
  const { isAuthenticated } = useAuth();
  const ref = { siteId, typeKey, entryId };

  return useQuery({
    queryKey: entryKey(ref),
    queryFn: ({ signal }) =>
      api.get<ContentEntryDetail>(entryPath(ref), { signal }),
    enabled:
      Boolean(siteId) &&
      Boolean(typeKey) &&
      Boolean(entryId) &&
      isAuthenticated &&
      options?.enabled !== false,
  });
}

export function useCreateContentEntry() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({
      siteId,
      typeKey,
      payload,
    }: {
      siteId: string;
      typeKey: string;
      payload: Payload;
    }) =>
      api.post<ContentEntryDetail>(
        adminUrl(siteId, `/content/${typeKey}`),
        payload,
      ),
    onSuccess: (_, { siteId, typeKey }) => {
      invalidateContentSummaries(queryClient, siteId);
      invalidateTypeEntries(queryClient, siteId, typeKey);
      queryClient.invalidateQueries({
        queryKey: ['content-entries', { siteId, typeKey }],
      });
      queryClient.invalidateQueries({ queryKey: ['archive', siteId] });
    },
  });
}

export function useUpdateContentEntry() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({ payload, ...ref }: EntryRef & { payload: Payload }) =>
      api.put<ContentEntryDetail>(entryPath(ref), payload),
    onSuccess: (detail, ref) => {
      storeEntryDetail(queryClient, ref, detail);
    },
  });
}

/** Archive, restore-from-archive, and delete all move an entry between the
 * live listing and the archive, so they share one invalidation set. */
function useRefreshEntryLists() {
  const queryClient = useQueryClient();
  return ({ siteId, typeKey }: Pick<EntryRef, 'siteId' | 'typeKey'>) => {
    invalidateContentSummaries(queryClient, siteId);
    // Refreshed when next opened: the entry on screen may be deleted now.
    queryClient.invalidateQueries({
      queryKey: ['content-entry', siteId, typeKey],
      refetchType: 'none',
    });
    queryClient.invalidateQueries({
      queryKey: ['content-entries', { siteId }],
    });
    queryClient.invalidateQueries({ queryKey: ['archive', siteId] });
    queryClient.invalidateQueries({ queryKey: ['audit-logs', { siteId }] });
  };
}

function useEntryLifecycleMutation(
  request: (ref: EntryRef) => Promise<unknown>,
) {
  const refresh = useRefreshEntryLists();
  return useMutation({
    mutationFn: request,
    onSuccess: (_, ref) => refresh(ref),
  });
}

function changeArchiveState(ref: EntryRef, action: 'archive' | 'restore') {
  return api.post(entryPath(ref, `/${action}`));
}

export function useBulkArchiveChange() {
  const refresh = useRefreshEntryLists();
  return useMutation({
    mutationFn: async ({
      siteId,
      typeKey,
      ids,
      action,
    }: {
      siteId: string;
      typeKey: string;
      ids: string[];
      action: 'archive' | 'restore';
    }) => {
      const failed: string[] = [];
      // Each entry retains its own permission check, audit and transaction.
      // Bound concurrency and refresh the lists once after the last batch.
      for (let start = 0; start < ids.length; start += 3) {
        const batch = ids.slice(start, start + 3);
        const results = await Promise.allSettled(
          batch.map((entryId) =>
            changeArchiveState({ siteId, typeKey, entryId }, action),
          ),
        );
        results.forEach((result, index) => {
          if (result.status === 'rejected') failed.push(batch[index]);
        });
      }
      return failed;
    },
    onSettled: (_, __, ref) => refresh(ref),
  });
}

export function useArchiveContentEntry() {
  return useEntryLifecycleMutation((ref) => changeArchiveState(ref, 'archive'));
}

export function useRestoreArchivedContentEntry() {
  return useEntryLifecycleMutation((ref) => changeArchiveState(ref, 'restore'));
}

export function useDeleteContentEntry() {
  return useEntryLifecycleMutation((ref) => api.delete(entryPath(ref)));
}

export function useTransitionContentEntry() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({
      transitionKey,
      base_version_id,
      scheduled_at,
      ...ref
    }: EntryRef & {
      transitionKey: string;
      base_version_id?: string;
      scheduled_at?: string;
    }) =>
      api.post<ContentEntryDetail>(
        entryPath(ref, `/transitions/${transitionKey}`),
        {
          ...(base_version_id ? { base_version_id } : {}),
          ...(scheduled_at ? { scheduled_at } : {}),
        },
      ),
    onSuccess: (detail, ref) => {
      storeEntryDetail(queryClient, ref, detail);
      queryClient.invalidateQueries({ queryKey: ['archive', ref.siteId] });
    },
  });
}

export function useContentVersions(
  siteId: string,
  typeKey: string,
  entryId: string,
  options?: { enabled?: boolean },
) {
  const { isAuthenticated } = useAuth();
  const ref = { siteId, typeKey, entryId };

  return useInfiniteQuery({
    queryKey: ['content-versions', siteId, typeKey, entryId],
    initialPageParam: 0,
    queryFn: ({ pageParam, signal }) =>
      api.getPaginated<ContentVersionSummary>(
        withQuery(entryPath(ref, '/versions'), {
          limit: 20,
          offset: pageParam,
        }),
        { signal },
      ),
    getNextPageParam: (lastPage) =>
      lastPage.hasMore ? lastPage.offset + lastPage.limit : undefined,
    enabled:
      Boolean(siteId && typeKey && entryId) &&
      isAuthenticated &&
      options?.enabled !== false,
  });
}

export function useVersionComparison(
  siteId: string,
  typeKey: string,
  entryId: string,
  baseVersionId: string,
  targetVersionId: string,
  options?: { enabled?: boolean },
) {
  const { isAuthenticated } = useAuth();
  const ref = { siteId, typeKey, entryId };

  return useQuery({
    queryKey: [
      'version-comparison',
      siteId,
      typeKey,
      entryId,
      baseVersionId,
      targetVersionId,
    ],
    queryFn: ({ signal }) =>
      api.get<VersionComparison>(
        withQuery(entryPath(ref, '/versions/compare'), {
          base_version_id: baseVersionId,
          target_version_id: targetVersionId,
        }),
        { signal },
      ),
    enabled:
      Boolean(siteId) &&
      Boolean(typeKey) &&
      Boolean(entryId) &&
      Boolean(baseVersionId) &&
      Boolean(targetVersionId) &&
      isAuthenticated &&
      options?.enabled !== false,
  });
}

export function useRestoreContentVersion() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({ versionId, ...ref }: EntryRef & { versionId: string }) =>
      api.post<ContentEntryDetail>(
        entryPath(ref, `/versions/${versionId}/restore`),
      ),
    onSuccess: (detail, ref) => {
      storeEntryDetail(queryClient, ref, detail);
      queryClient.invalidateQueries({
        queryKey: ['content-versions', ref.siteId, ref.typeKey, ref.entryId],
      });
    },
  });
}

export function useArchivedContent(
  siteId: string,
  options?: Partial<
    Omit<ContentEntriesParams, 'siteId' | 'locale' | 'stage'>
  > & { enabled?: boolean },
) {
  const { isAuthenticated } = useAuth();
  const { enabled, typeKey, ...filters } = options ?? {};

  return useQuery({
    queryKey: ['archive', siteId, typeKey ?? '', filters],
    queryFn: ({ signal }) =>
      api.getPaginated<ContentEntry>(
        withQuery(adminUrl(siteId, '/archive'), {
          type: typeKey,
          ...filters,
        }),
        { signal },
      ),
    enabled: Boolean(siteId) && isAuthenticated && enabled !== false,
  });
}

export interface ContentStats {
  authors?: { id: string; name: string }[];
  all: number;
  /** In every language, unlike the other counts. */
  archived: number;
  stages: Record<string, number>;
}

export function useContentStats(
  siteId: string,
  typeKey: string,
  locale?: string,
) {
  const { isAuthenticated } = useAuth();
  return useQuery({
    queryKey: ['content-count', siteId, typeKey, locale ?? ''],
    queryFn: ({ signal }) =>
      api.get<ContentStats>(
        withQuery(adminUrl(siteId, `/content/${typeKey}/stats`), { locale }),
        { signal },
      ),
    enabled: Boolean(siteId && typeKey) && isAuthenticated,
    staleTime: 30_000,
  });
}

/** Seeds the entry cache with the server's response, then refreshes its
 * translations and every listing that may show it. */
function storeEntryDetail(
  queryClient: QueryClient,
  ref: EntryRef,
  detail: ContentEntryDetail,
) {
  invalidateContentSummaries(queryClient, ref.siteId);
  // Saves answer without the preview setup, which only reading returns.
  queryClient.setQueryData<ContentEntryDetail>(entryKey(ref), (current) => ({
    ...detail,
    preview: detail.preview ?? current?.preview,
  }));
  invalidateTypeEntries(queryClient, ref.siteId, ref.typeKey, ref.entryId);
  queryClient.invalidateQueries({ queryKey: ['content-entries'] });
}

/**
 * Refreshes every open entry of a type. A change to one entry also changes
 * its translations: they list it and share fields with it. `freshEntryId`
 * names an entry whose current state was just stored and needs no refresh,
 * unless it is already being read: that read restarts, because its response
 * may predate the change and would replace the stored state.
 */
export function invalidateTypeEntries(
  queryClient: QueryClient,
  siteId: string,
  typeKey?: string,
  freshEntryId?: string,
) {
  const fresh =
    typeKey && freshEntryId
      ? hashKey(entryKey({ siteId, typeKey, entryId: freshEntryId }))
      : undefined;
  void queryClient.invalidateQueries({
    queryKey: typeKey
      ? ['content-entry', siteId, typeKey]
      : ['content-entry', siteId],
    predicate: (query) =>
      query.queryHash !== fresh || query.state.fetchStatus !== 'idle',
  });
}

function invalidateContentSummaries(queryClient: QueryClient, siteId: string) {
  void queryClient.invalidateQueries({
    queryKey: queryKeys.contentDashboard(siteId),
  });
  void queryClient.invalidateQueries({ queryKey: ['content-count', siteId] });
}
