import { useQuery } from '@tanstack/react-query';
import { api, type Settings } from '@/lib/api';

export function usePublicSettings() {
  return useQuery({
    queryKey: ['settings', 'public'],
    queryFn: () => api.get<Settings>('/settings/public'),
  });
}
