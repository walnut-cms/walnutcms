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
  type WebhookCreateResponse,
  type WebhookDelivery,
  type WebhookDeliveryDetail,
  type WebhookEndpoint,
  type WebhookEndpointInput,
  type WebhookMetadata,
  type WebhookSecretResponse,
  type WebhookStats,
  withQuery,
} from '@/lib/api';

const webhookKeys = {
  all: (siteId: string) => ['webhooks', siteId] as const,
  list: (siteId: string, params: Record<string, unknown>) =>
    [...webhookKeys.all(siteId), 'list', params] as const,
  stats: (siteId: string) => [...webhookKeys.all(siteId), 'stats'] as const,
  metadata: (siteId: string) =>
    [...webhookKeys.all(siteId), 'metadata'] as const,
  detail: (siteId: string, id: string) =>
    [...webhookKeys.all(siteId), 'detail', id] as const,
  deliveries: (siteId: string, id: string, params: Record<string, unknown>) =>
    [...webhookKeys.detail(siteId, id), 'deliveries', params] as const,
  delivery: (siteId: string, id: string, deliveryId: string) =>
    [...webhookKeys.detail(siteId, id), 'delivery', deliveryId] as const,
};

function endpointRequest(input: WebhookEndpointInput) {
  const { payload_mode, payload_mappings, ...rest } = input;
  return {
    ...rest,
    payload: { mode: payload_mode, mappings: payload_mappings },
  };
}

export function useWebhookMetadata(siteId: string) {
  const { isAuthenticated } = useAuth();
  return useQuery({
    queryKey: webhookKeys.metadata(siteId),
    queryFn: () =>
      api.get<WebhookMetadata>(adminUrl(siteId, '/webhooks/metadata')),
    enabled: Boolean(siteId) && isAuthenticated,
    staleTime: Infinity,
  });
}

export function useWebhookStats(siteId: string) {
  const { isAuthenticated } = useAuth();
  return useQuery({
    queryKey: webhookKeys.stats(siteId),
    queryFn: () => api.get<WebhookStats>(adminUrl(siteId, '/webhooks/stats')),
    enabled: Boolean(siteId) && isAuthenticated,
    refetchInterval: 30_000,
  });
}

export function useWebhooks(
  siteId: string,
  params: {
    search?: string;
    status?: string;
    health?: string;
    limit: number;
    offset: number;
  },
) {
  const { isAuthenticated } = useAuth();
  return useQuery({
    queryKey: webhookKeys.list(siteId, params),
    queryFn: () =>
      api.getPaginated<WebhookEndpoint>(
        withQuery(adminUrl(siteId, '/webhooks'), params),
      ),
    enabled: Boolean(siteId) && isAuthenticated,
    placeholderData: keepPreviousData,
  });
}

export function useWebhook(siteId: string, webhookId?: string) {
  const { isAuthenticated } = useAuth();
  return useQuery({
    queryKey: webhookKeys.detail(siteId, webhookId || ''),
    queryFn: () =>
      api.get<WebhookEndpoint>(
        adminUrl(siteId, `/webhooks/${webhookId as string}`),
      ),
    enabled: Boolean(siteId && webhookId) && isAuthenticated,
  });
}

export function useWebhookMutations() {
  const queryClient = useQueryClient();
  const invalidate = (siteId: string, webhookId?: string) => {
    queryClient.invalidateQueries({ queryKey: webhookKeys.all(siteId) });
    if (webhookId) {
      queryClient.invalidateQueries({
        queryKey: webhookKeys.detail(siteId, webhookId),
      });
    }
  };
  return {
    create: useMutation({
      mutationFn: ({
        siteId,
        input,
      }: {
        siteId: string;
        input: WebhookEndpointInput;
      }) =>
        api.post<WebhookCreateResponse>(
          adminUrl(siteId, '/webhooks'),
          endpointRequest(input),
        ),
      onSuccess: (_, { siteId }) => invalidate(siteId),
    }),
    update: useMutation({
      mutationFn: ({
        siteId,
        webhookId,
        input,
      }: {
        siteId: string;
        webhookId: string;
        input: WebhookEndpointInput;
      }) =>
        api.put<WebhookEndpoint>(
          adminUrl(siteId, `/webhooks/${webhookId}`),
          endpointRequest(input),
        ),
      onSuccess: (_, { siteId, webhookId }) => invalidate(siteId, webhookId),
    }),
    remove: useMutation({
      mutationFn: ({
        siteId,
        webhookId,
      }: {
        siteId: string;
        webhookId: string;
      }) => api.delete(adminUrl(siteId, `/webhooks/${webhookId}`)),
      onSuccess: (_, { siteId }) => invalidate(siteId),
    }),
    status: useMutation({
      mutationFn: ({
        siteId,
        webhookId,
        action,
      }: {
        siteId: string;
        webhookId: string;
        action: 'pause' | 'resume';
      }) =>
        api.post<WebhookEndpoint>(
          adminUrl(siteId, `/webhooks/${webhookId}/${action}`),
        ),
      onSuccess: (_, { siteId, webhookId }) => invalidate(siteId, webhookId),
    }),
    rotate: useMutation({
      mutationFn: ({
        siteId,
        webhookId,
      }: {
        siteId: string;
        webhookId: string;
      }) =>
        api.post<WebhookSecretResponse>(
          adminUrl(siteId, `/webhooks/${webhookId}/rotate-secret`),
        ),
      onSuccess: (_, { siteId, webhookId }) => invalidate(siteId, webhookId),
    }),
    test: useMutation({
      mutationFn: ({
        siteId,
        webhookId,
        eventType,
      }: {
        siteId: string;
        webhookId: string;
        eventType: string;
      }) =>
        api.post<{ delivery_id: string; status: string }>(
          adminUrl(siteId, `/webhooks/${webhookId}/test`),
          { event_type: eventType },
        ),
      onSuccess: (_, { siteId, webhookId }) => invalidate(siteId, webhookId),
    }),
  };
}

export function useWebhookDeliveries(
  siteId: string,
  webhookId: string,
  params: { status?: string; test?: string; limit: number; offset: number },
) {
  const { isAuthenticated } = useAuth();
  return useQuery({
    queryKey: webhookKeys.deliveries(siteId, webhookId, params),
    queryFn: () =>
      api.getPaginated<WebhookDelivery>(
        withQuery(
          adminUrl(siteId, `/webhooks/${webhookId}/deliveries`),
          params,
        ),
      ),
    enabled: Boolean(siteId && webhookId) && isAuthenticated,
    placeholderData: keepPreviousData,
    refetchInterval: (query) =>
      query.state.data?.items.some(
        (item) => item.status === 'pending' || item.status === 'processing',
      )
        ? 2_000
        : false,
  });
}

export function useWebhookDelivery(
  siteId: string,
  webhookId: string,
  deliveryId?: string,
) {
  const { isAuthenticated } = useAuth();
  return useQuery({
    queryKey: webhookKeys.delivery(siteId, webhookId, deliveryId || ''),
    queryFn: () =>
      api.get<WebhookDeliveryDetail>(
        adminUrl(
          siteId,
          `/webhooks/${webhookId}/deliveries/${deliveryId as string}`,
        ),
      ),
    enabled: Boolean(siteId && webhookId && deliveryId) && isAuthenticated,
    refetchInterval: (query) =>
      query.state.data?.status === 'pending' ||
      query.state.data?.status === 'processing'
        ? 2_000
        : false,
  });
}

export function useReplayWebhookDelivery() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({
      siteId,
      webhookId,
      deliveryId,
      reason,
    }: {
      siteId: string;
      webhookId: string;
      deliveryId: string;
      reason: string;
    }) =>
      api.post<{ delivery_id: string; status: string }>(
        adminUrl(
          siteId,
          `/webhooks/${webhookId}/deliveries/${deliveryId}/replay`,
        ),
        { reason },
      ),
    onSuccess: (_, { siteId, webhookId }) =>
      queryClient.invalidateQueries({
        queryKey: webhookKeys.detail(siteId, webhookId),
      }),
  });
}
