import { PauseCircle } from '@phosphor-icons/react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from '@/components/ui/alert-dialog';
import { Button } from '@/components/ui/button';
import { Notice } from '@/components/ui/notice';
import { useAuth } from '@/contexts/AuthContext';
import { useBackupConfig } from '@/hooks/useBackupConfig';
import { api } from '@/lib/api';
import { queryKeys } from '@/lib/queryKeys';
import { errorMessage } from '@/lib/utils';

/**
 * Shown on a copy restored onto a new server. It does no background work until
 * a super admin activates it, so it can't act alongside the original server.
 */
export function PausedServerNotice() {
  const { t } = useTranslation(['settings', 'common']);
  const { user } = useAuth();
  const { data: backupConfig } = useBackupConfig(user?.role === 'super_admin');
  const queryClient = useQueryClient();
  const [confirming, setConfirming] = useState(false);
  const activate = useMutation({
    mutationFn: () => api.post('/admin/backups/activate', {}),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: queryKeys.backupConfig });
      toast.success(t('backup.paused.activated'));
    },
    onError: (error: Error) => {
      toast.error(errorMessage(error));
    },
  });

  if (!backupConfig?.instance_paused) return null;

  return (
    <>
      <Notice tone="warning" className="mb-5 items-center">
        <PauseCircle />
        <div className="flex-1">
          <p className="font-medium">{t('backup.paused.title')}</p>
          <p>{t('backup.paused.description')}</p>
        </div>
        <Button
          variant="outline"
          size="sm"
          disabled={activate.isPending}
          onClick={() => setConfirming(true)}
        >
          {t('backup.paused.activate')}
        </Button>
      </Notice>
      <AlertDialog open={confirming} onOpenChange={setConfirming}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('backup.paused.confirmTitle')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('backup.paused.confirmDescription')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common:actions.cancel')}</AlertDialogCancel>
            <AlertDialogAction onClick={() => activate.mutate()}>
              {t('backup.paused.activate')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}
