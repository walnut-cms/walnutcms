import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useAuth } from '@/contexts/AuthContext';
import { api, type Role, type RolesResponse } from '@/lib/api';

interface RoleInput {
  name: string;
  description?: string;
  permissions: string[];
}

export function useRoles(options?: { enabled?: boolean }) {
  const { isAuthenticated } = useAuth();
  return useQuery({
    queryKey: ['roles'],
    queryFn: () => api.get<RolesResponse>('/admin/roles'),
    enabled: isAuthenticated && options?.enabled !== false,
  });
}

export function useCreateRole() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (input: RoleInput) => api.post<Role>('/admin/roles', input),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['roles'] });
    },
  });
}

export function useUpdateRole() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: ({ key, ...input }: RoleInput & { key: string }) =>
      api.put<Role>(`/admin/roles/${key}`, input),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['roles'] });
    },
  });
}

export function useDeleteRole() {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn: (key: string) => api.delete(`/admin/roles/${key}`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['roles'] });
    },
  });
}
