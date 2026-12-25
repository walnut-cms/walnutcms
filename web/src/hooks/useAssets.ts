import {
  type InfiniteData,
  keepPreviousData,
  type QueryClient,
  useInfiniteQuery,
  useMutation,
  useQuery,
  useQueryClient,
} from '@tanstack/react-query';
import { useAuth } from '@/contexts/AuthContext';
import {
  type ApiError,
  type Asset,
  type AssetStats,
  type AssetTransform,
  adminUrl,
  api,
  type PaginatedResponse,
  withQuery,
} from '@/lib/api';
import { buildAssetUploadForm } from '@/lib/assetUpload';
import {
  browserCanRender,
  loadOriginal,
  RenditionUnavailableError,
  renderImage,
} from '@/lib/imageRendition';
import { queryKeys } from '@/lib/queryKeys';

interface AssetsParams {
  siteId: string;
  search?: string;
  limit?: number;
  offset?: number;
  /** Folder UUID, or 'root' for assets in no folder. Undefined lists all folders. */
  folderId?: string;
  /** Broad media kind filter. Undefined lists every kind. */
  type?: 'image' | 'document';
}

/** The most assets the API returns at once. */
const MAX_PAGE_SIZE = 1000;

/**
 * The pages a refetch already received, keyed by its abort signal, which every
 * page of one refetch shares.
 */
const refetchedAssets = new WeakMap<AbortSignal, PaginatedResponse<Asset>>();

/**
 * Loads one page of an infinite list. A refetch asks for every loaded page in
 * turn, so after an upload a long-scrolled library would send one request per
 * page. Its first page loads them all together and the rest are cut from that.
 */
async function getInfiniteAssetPage(
  offset: number,
  limit: number,
  loadedPages: number,
  signal: AbortSignal,
  load: (limit: number, offset: number) => Promise<PaginatedResponse<Asset>>,
): Promise<PaginatedResponse<Asset>> {
  let batch = refetchedAssets.get(signal);
  if (offset === 0 && loadedPages > 1) {
    const pages = Math.min(loadedPages, Math.floor(MAX_PAGE_SIZE / limit));
    batch = await load(pages * limit, 0);
    refetchedAssets.set(signal, batch);
  }
  if (!batch || offset >= batch.limit) return load(limit, offset);
  return {
    items: batch.items.slice(offset, offset + limit),
    total: batch.total,
    limit,
    offset,
    hasMore: offset + limit < batch.total,
  };
}

export function useInfiniteAssets(
  params: Omit<AssetsParams, 'limit' | 'offset'>,
  options?: { enabled?: boolean; pageSize?: number },
) {
  const { isAuthenticated } = useAuth();
  const pageSize = options?.pageSize ?? 24;

  return useInfiniteQuery({
    queryKey: [...queryKeys.assets, 'infinite', params, pageSize],
    initialPageParam: 0,
    queryFn: ({ pageParam, signal, client, queryKey }) =>
      getInfiniteAssetPage(
        pageParam,
        pageSize,
        client.getQueryData<InfiniteData<PaginatedResponse<Asset>>>(queryKey)
          ?.pages.length ?? 0,
        signal,
        (limit, offset) =>
          api.getPaginated<Asset>(
            withQuery(adminUrl(params.siteId, '/assets'), {
              search: params.search,
              folder_id: params.folderId,
              type: params.type,
              limit,
              offset,
            }),
            { signal },
          ),
      ),
    getNextPageParam: (lastPage) =>
      lastPage.hasMore ? lastPage.offset + lastPage.limit : undefined,
    enabled: !!params.siteId && isAuthenticated && options?.enabled !== false,
  });
}

export interface AssetDeletionResult {
  status?: 'pending';
  deleted?: number;
  pending?: number;
}

export function useAssets(
  params: AssetsParams,
  options?: { enabled?: boolean },
) {
  const { isAuthenticated } = useAuth();

  const url = withQuery(adminUrl(params.siteId, '/assets'), {
    search: params.search,
    limit: params.limit || undefined,
    offset: params.offset || undefined,
    folder_id: params.folderId,
    type: params.type,
  });

  return useQuery({
    queryKey: [...queryKeys.assets, params],
    queryFn: ({ signal }) => api.getPaginated<Asset>(url, { signal }),
    enabled: !!params.siteId && isAuthenticated && options?.enabled !== false,
    placeholderData: keepPreviousData,
  });
}

export function useAsset(
  siteId: string,
  assetId: string,
  options?: { enabled?: boolean; refetchInterval?: number | false },
) {
  const { isAuthenticated } = useAuth();

  return useQuery({
    queryKey: [...queryKeys.assets, 'detail', siteId, assetId],
    queryFn: () => api.get<Asset>(adminUrl(siteId, `/assets/${assetId}`)),
    enabled:
      !!siteId && !!assetId && isAuthenticated && options?.enabled !== false,
    refetchInterval: options?.refetchInterval,
  });
}

export function useAssetStats(siteId: string) {
  const { isAuthenticated } = useAuth();

  return useQuery({
    queryKey: [...queryKeys.assetStats, siteId],
    queryFn: () => api.get<AssetStats>(adminUrl(siteId, '/assets/stats')),
    enabled: !!siteId && isAuthenticated,
  });
}

/** Counts and storage change with every asset mutation, so listings and
 * stats are always invalidated together. */
export function invalidateAssetQueries(queryClient: QueryClient) {
  queryClient.invalidateQueries({ queryKey: queryKeys.assets });
  queryClient.invalidateQueries({ queryKey: queryKeys.assetStats });
}

type CachedAssets =
  | Asset
  | PaginatedResponse<Asset>
  | InfiniteData<PaginatedResponse<Asset>>;

/**
 * Writes an asset's edited text into every cached listing. The edit moves no
 * asset and changes no count, so the loaded pages are not fetched again.
 */
function storeAssetText(
  queryClient: QueryClient,
  { id, alt_text, caption }: Asset,
) {
  const update = (asset: Asset) =>
    asset.id === id ? { ...asset, alt_text, caption } : asset;
  const updatePage = (page: PaginatedResponse<Asset>) => ({
    ...page,
    items: page.items.map(update),
  });
  const updateCached = (cached: CachedAssets) => {
    if ('pages' in cached) {
      return { ...cached, pages: cached.pages.map(updatePage) };
    }
    return 'items' in cached ? updatePage(cached) : update(cached);
  };

  const queries = queryClient
    .getQueryCache()
    .findAll({ queryKey: queryKeys.assets });
  for (const { queryKey, state } of queries) {
    // Writing data marks a query fresh, so one that already had to refetch,
    // or whose running request may hold the old text, still has to. So does
    // a search, which matches on this text.
    const mustRefetch =
      state.isInvalidated ||
      state.fetchStatus !== 'idle' ||
      queryKey.some(
        (part) =>
          typeof part === 'object' &&
          Boolean((part as Partial<AssetsParams> | null)?.search),
      );
    if (state.data) {
      queryClient.setQueryData(
        queryKey,
        updateCached(state.data as CachedAssets),
        { updatedAt: state.dataUpdatedAt },
      );
    }
    if (mustRefetch) {
      void queryClient.invalidateQueries({ queryKey, exact: true });
    }
  }
}

export function useUploadAsset() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: async ({
      siteId,
      file,
      altText,
    }: {
      siteId: string;
      file: File;
      altText?: string;
    }) => {
      const formData = await buildAssetUploadForm(file, { alt_text: altText });
      return api.upload<Asset>(adminUrl(siteId, '/assets'), formData);
    },
    onSuccess: () => {
      invalidateAssetQueries(queryClient);
    },
  });
}

export function useUpdateAsset() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      siteId,
      id,
      alt_text,
      caption,
    }: {
      siteId: string;
      id: string;
      alt_text: string;
      caption?: string;
    }) =>
      api.put<Asset>(adminUrl(siteId, `/assets/${id}`), { alt_text, caption }),
    onSuccess: (asset) => storeAssetText(queryClient, asset),
  });
}

export function useDeleteAsset() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ siteId, id }: { siteId: string; id: string }) =>
      api.delete<AssetDeletionResult>(adminUrl(siteId, `/assets/${id}`)),
    onSuccess: () => {
      invalidateAssetQueries(queryClient);
    },
  });
}

export function useMoveAsset() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      siteId,
      id,
      folderId,
    }: {
      siteId: string;
      id: string;
      folderId: string | null;
    }) =>
      api.put<Asset>(adminUrl(siteId, `/assets/${id}/folder`), {
        folder_id: folderId,
      }),
    onSuccess: () => {
      invalidateAssetQueries(queryClient);
    },
  });
}

export function useBulkMoveAssets() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      siteId,
      ids,
      folderId,
    }: {
      siteId: string;
      ids: string[];
      folderId: string | null;
    }) =>
      api.put<{ moved: number }>(adminUrl(siteId, '/assets/bulk/folder'), {
        ids,
        folder_id: folderId,
      }),
    onSuccess: () => {
      invalidateAssetQueries(queryClient);
    },
  });
}

/** `ready` carries the updated asset; `pending` means the server renders it. */
export type ImageVariantResult =
  | { status: 'ready'; asset: Asset }
  | { status: 'pending' };

/**
 * Renders the variant in the browser and uploads the result. When the browser
 * cannot render it (format, size, storage without CORS) or the server rejects
 * the rendition, the transform is sent alone and the server renders it.
 */
async function putImageVariant(
  siteId: string,
  asset: Asset,
  name: string,
  transform: AssetTransform,
): Promise<ImageVariantResult> {
  const endpoint = adminUrl(siteId, `/assets/${asset.id}/variants/${name}`);
  const rendition = await renderVariantInBrowser(asset, transform);
  if (rendition) {
    const formData = new FormData();
    formData.append('transform', JSON.stringify(transform));
    formData.append('file', rendition, name);
    try {
      return {
        status: 'ready',
        asset: await api.upload<Asset>(endpoint, formData, 'PUT'),
      };
    } catch (error) {
      if ((error as ApiError).code !== 'invalid_rendition') throw error;
    }
  }
  await api.put(endpoint, transform);
  return { status: 'pending' };
}

async function renderVariantInBrowser(asset: Asset, transform: AssetTransform) {
  if (!asset.width || !asset.height || !browserCanRender(asset.mime_type)) {
    return null;
  }
  try {
    const original = await loadOriginal(asset.url);
    return await renderImage(original, asset.mime_type, transform, {
      width: asset.width,
      height: asset.height,
    });
  } catch (error) {
    if (error instanceof RenditionUnavailableError) return null;
    throw error;
  }
}

export function usePutImageVariant() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      siteId,
      asset,
      name,
      transform,
    }: {
      siteId: string;
      asset: Asset;
      name: string;
      transform: AssetTransform;
    }) => putImageVariant(siteId, asset, name, transform),
    onSuccess: () => invalidateAssetQueries(queryClient),
  });
}

export function useDeleteImageVariant() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      siteId,
      assetId,
      name,
    }: {
      siteId: string;
      assetId: string;
      name: string;
    }) =>
      api.delete<AssetDeletionResult>(
        adminUrl(siteId, `/assets/${assetId}/variants/${name}`),
      ),
    onSuccess: () => invalidateAssetQueries(queryClient),
  });
}

export function useBulkDeleteAssets() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ siteId, ids }: { siteId: string; ids: string[] }) =>
      api.deleteWithBody<{ deleted: number; pending: number }>(
        adminUrl(siteId, '/assets/bulk'),
        { ids },
      ),
    onSuccess: () => {
      invalidateAssetQueries(queryClient);
    },
  });
}
