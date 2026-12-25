import { useQuery } from '@tanstack/react-query';
import { api, type BackupConfig } from '@/lib/api';
import { queryKeys } from '@/lib/queryKeys';

/** The backup settings. Only super admins can read them. */
export function useBackupConfig(enabled = true) {
  return useQuery({
    queryKey: queryKeys.backupConfig,
    queryFn: () => api.get<BackupConfig>('/admin/backups/config'),
    enabled,
  });
}
