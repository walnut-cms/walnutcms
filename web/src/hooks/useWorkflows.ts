import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useAuth } from '@/contexts/AuthContext';
import { adminUrl, api, type WorkflowDefinition } from '@/lib/api';
import { queryKeys } from '@/lib/queryKeys';

export function useWorkflows(siteId: string) {
  const { isAuthenticated } = useAuth();

  return useQuery({
    queryKey: queryKeys.workflows(siteId),
    queryFn: () =>
      api.get<WorkflowDefinition[]>(adminUrl(siteId, '/workflows')),
    enabled: Boolean(siteId) && isAuthenticated,
  });
}

export function useUpdateWorkflows() {
  const queryClient = useQueryClient();

  return useMutation({
    mutationFn: ({
      siteId,
      workflows,
    }: {
      siteId: string;
      workflows: WorkflowDefinition[];
    }) =>
      api.put<WorkflowDefinition[]>(adminUrl(siteId, '/workflows'), workflows),
    onSuccess: (_, variables) => {
      queryClient.invalidateQueries({
        queryKey: queryKeys.workflows(variables.siteId),
      });
      queryClient.invalidateQueries({
        queryKey: queryKeys.contentTypes(variables.siteId),
      });
    },
  });
}
