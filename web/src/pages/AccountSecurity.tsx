import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { AgentConnections } from '@/components/account/AgentConnections';
import { LanguagePreference } from '@/components/account/LanguagePreference';
import { PasswordChangeForm } from '@/components/account/PasswordChangeForm';
import { ProfileForm } from '@/components/account/ProfileForm';
import {
  TwoFactorEnrollmentDialog,
  type TwoFactorStatus,
  useTwoFactorEnrollment,
} from '@/components/account/TwoFactorEnrollment';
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
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Card, CardContent } from '@/components/ui/card';
import {
  Page,
  PageDescription,
  PageHeading,
  PageTitle,
} from '@/components/ui/page';
import {
  Section,
  SectionAction,
  SectionContent,
  SectionDescription,
  SectionHeader,
  SectionTitle,
} from '@/components/ui/section';
import { StatusBadge } from '@/components/ui/status-badge';
import { useAuth } from '@/contexts/AuthContext';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { api, type UserSession } from '@/lib/api';
import { formatDate, formatDateTime, formatDeviceName } from '@/lib/format';
import { errorMessage } from '@/lib/utils';

export function AccountSecurity() {
  const { t } = useTranslation(['account', 'common']);
  const queryClient = useQueryClient();
  const { refreshUser, user } = useAuth();
  const enrollment = useTwoFactorEnrollment();
  const { beginSetup, regenerateCodes } = enrollment;
  const [disableOpen, setDisableOpen] = useState(false);

  const { data: status, isLoading: statusLoading } = useQuery({
    queryKey: ['two-factor-status'],
    queryFn: () => api.get<TwoFactorStatus>('/auth/two-factor'),
  });
  const { data: sessions = [], isLoading: sessionsLoading } = useQuery({
    queryKey: ['device-sessions'],
    queryFn: () => api.get<UserSession[]>('/auth/sessions'),
  });

  const disableTwoFactor = useMutation({
    mutationFn: () => api.delete('/auth/two-factor'),
    onSuccess: async () => {
      setDisableOpen(false);
      await queryClient.invalidateQueries({ queryKey: ['two-factor-status'] });
      await queryClient.invalidateQueries({ queryKey: ['device-sessions'] });
      await refreshUser();
      toast.success(t('security.twoFactor.disabledToast'));
    },
    onError: (error: Error) => toast.error(errorMessage(error)),
  });
  const { confirmDelete, dialog: confirmDeleteDialog } = useConfirmDelete();
  const revokeSession = useMutation({
    mutationFn: (sessionId: string) =>
      api.delete(`/auth/sessions/${sessionId}`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['device-sessions'] });
      toast.success(t('security.sessions.revoked'));
    },
    onError: (error: Error) => toast.error(errorMessage(error)),
  });

  return (
    <Page className="max-w-5xl">
      <PageHeading>
        <PageTitle>{t('security.title')}</PageTitle>
        <PageDescription>{t('security.description')}</PageDescription>
      </PageHeading>

      <Card>
        <CardContent className="px-6 py-2">
          {user && <ProfileForm user={user} />}

          <LanguagePreference />

          <Section>
            <SectionHeader>
              <SectionTitle>{t('security.password.title')}</SectionTitle>
              <SectionDescription>
                {t('security.password.description')}
              </SectionDescription>
            </SectionHeader>
            <SectionContent>
              <PasswordChangeForm
                onSuccess={() => toast.success(t('security.password.updated'))}
              />
            </SectionContent>
          </Section>

          <Section>
            <SectionHeader>
              <SectionTitle>{t('security.twoFactor.title')}</SectionTitle>
              <SectionDescription>
                {t('security.twoFactor.description')}
              </SectionDescription>
              <SectionAction>
                <StatusBadge tone={status?.enabled ? 'success' : 'neutral'}>
                  {status?.enabled
                    ? t('security.twoFactor.enabled')
                    : t('security.twoFactor.disabled')}
                </StatusBadge>
              </SectionAction>
            </SectionHeader>
            <SectionContent>
              {statusLoading ? (
                <p className="text-sm text-muted-foreground">
                  {t('security.twoFactor.loading')}
                </p>
              ) : status?.enabled ? (
                <>
                  <p className="text-sm text-muted-foreground">
                    {status.enabled_at
                      ? t('security.twoFactor.activeSince', {
                          date: formatDate(status.enabled_at),
                          count: status.recovery_codes_remaining,
                        })
                      : t('security.twoFactor.active', {
                          count: status.recovery_codes_remaining,
                        })}
                  </p>
                  <div className="flex flex-wrap gap-2">
                    <Button
                      variant="outline"
                      onClick={() => beginSetup.mutate()}
                      disabled={beginSetup.isPending}
                    >
                      {t('security.twoFactor.replace')}
                    </Button>
                    <Button
                      variant="outline"
                      onClick={() => regenerateCodes.mutate()}
                      disabled={regenerateCodes.isPending}
                    >
                      {t('security.twoFactor.regenerate')}
                    </Button>
                    {!user?.two_factor_required && (
                      <Button
                        variant="destructive"
                        onClick={() => setDisableOpen(true)}
                      >
                        {t('security.twoFactor.disable')}
                      </Button>
                    )}
                  </div>
                  {user?.two_factor_required && (
                    <p className="text-xs text-muted-foreground">
                      {t('security.twoFactor.required')}
                    </p>
                  )}
                </>
              ) : (
                <>
                  <p className="text-sm text-muted-foreground">
                    {t('security.twoFactor.apps')}
                  </p>
                  <Button
                    className="w-fit"
                    variant="outline"
                    onClick={() => beginSetup.mutate()}
                    disabled={beginSetup.isPending}
                  >
                    {beginSetup.isPending
                      ? t('security.twoFactor.starting')
                      : t('security.twoFactor.setUp')}
                  </Button>
                </>
              )}
            </SectionContent>
          </Section>

          <Section>
            <SectionHeader>
              <SectionTitle>{t('security.sessions.title')}</SectionTitle>
              <SectionDescription>
                {t('security.sessions.description')}
              </SectionDescription>
            </SectionHeader>
            <SectionContent>
              {sessionsLoading ? (
                <p className="text-sm text-muted-foreground">
                  {t('security.sessions.loading')}
                </p>
              ) : sessions.length === 0 ? (
                <p className="text-sm text-muted-foreground">
                  {t('security.sessions.empty')}
                </p>
              ) : (
                <div className="divide-y rounded-md border">
                  {sessions.map((session) => (
                    <div
                      key={session.id}
                      className="flex items-center justify-between gap-4 p-4"
                    >
                      <div className="min-w-0 space-y-1">
                        <div className="flex items-center gap-2">
                          <p
                            className="truncate text-sm font-medium"
                            title={session.device_name}
                          >
                            {formatDeviceName(session.device_name)}
                          </p>
                          {session.is_current && (
                            <Badge>{t('security.sessions.current')}</Badge>
                          )}
                        </div>
                        <p className="text-xs text-muted-foreground">
                          {t('security.sessions.meta', {
                            ip:
                              session.ip_address ||
                              t('security.sessions.unknownIp'),
                            date: formatDateTime(session.last_seen_at),
                          })}
                        </p>
                      </div>
                      {!session.is_current && (
                        <Button
                          size="sm"
                          variant="outline"
                          disabled={revokeSession.isPending}
                          onClick={async () => {
                            const confirmed = await confirmDelete({
                              title: t('security.sessions.revokeTitle', {
                                device: formatDeviceName(session.device_name),
                              }),
                              description: t(
                                'security.sessions.revokeDescription',
                              ),
                              confirmLabel: t('security.sessions.revoke'),
                            });
                            if (confirmed) revokeSession.mutate(session.id);
                          }}
                        >
                          {t('security.sessions.revoke')}
                        </Button>
                      )}
                    </div>
                  ))}
                </div>
              )}
            </SectionContent>
          </Section>

          <Section>
            <SectionHeader>
              <SectionTitle>{t('security.apps.title')}</SectionTitle>
              <SectionDescription>
                {t('security.apps.description')}
              </SectionDescription>
            </SectionHeader>
            <SectionContent>
              <AgentConnections
                scope="mine"
                emptyText={t('security.apps.empty')}
              />
            </SectionContent>
          </Section>
        </CardContent>
      </Card>

      <TwoFactorEnrollmentDialog flow={enrollment} />

      <AlertDialog open={disableOpen} onOpenChange={setDisableOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>
              {t('security.twoFactor.disableTitle')}
            </AlertDialogTitle>
            <AlertDialogDescription>
              {t('security.twoFactor.disableDescription')}
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>{t('common:actions.cancel')}</AlertDialogCancel>
            <AlertDialogAction
              onClick={() => disableTwoFactor.mutate()}
              disabled={disableTwoFactor.isPending}
            >
              {t('security.twoFactor.disable')}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
      {confirmDeleteDialog}
    </Page>
  );
}
