import { keepPreviousData, useQuery } from '@tanstack/react-query';
import { useAuth } from '@/contexts/AuthContext';
import { type AuditLog, adminUrl, api, withQuery } from '@/lib/api';

interface AuditLogsParams {
  siteId: string;
  action?: string;
  entityType?: string;
  search?: string;
  limit?: number;
  offset?: number;
}

export function useAuditLogs(
  params: AuditLogsParams,
  options?: { enabled?: boolean },
) {
  const { isAuthenticated } = useAuth();
  const url = withQuery(adminUrl(params.siteId, '/audit-logs'), {
    action: params.action,
    entity_type: params.entityType,
    search: params.search,
    limit: params.limit || undefined,
    offset: params.offset || undefined,
  });

  return useQuery({
    queryKey: ['audit-logs', params],
    queryFn: () => api.getPaginated<AuditLog>(url),
    enabled: !!params.siteId && isAuthenticated && options?.enabled !== false,
    placeholderData: keepPreviousData,
  });
}
