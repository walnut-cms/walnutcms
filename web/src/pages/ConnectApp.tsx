import { Robot, SignOut, Warning } from '@phosphor-icons/react';
import { useMutation, useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { Trans, useTranslation } from 'react-i18next';
import { useNavigate, useParams } from 'react-router';
import { toast } from 'sonner';
import {
  OnboardingShell,
  OnboardingStep,
  StepActions,
} from '@/components/onboarding/OnboardingShell';
import { Button } from '@/components/ui/button';
import { Checkbox } from '@/components/ui/checkbox';
import { Label } from '@/components/ui/label';
import { Notice } from '@/components/ui/notice';
import { useAuth } from '@/contexts/AuthContext';
import {
  type AgentAuthorization,
  type AgentRedirect,
  type AgentScopeKey,
  type ApiError,
  api,
} from '@/lib/api';
import { leaveApp } from '@/lib/browser';
import { roleLabel } from '@/lib/constants';
import { formatList, formatTime } from '@/lib/format';
import { errorMessage } from '@/lib/utils';

// Publishing is opt-in on the consent screen even when the app asks for it.
const OPT_IN_SCOPES: readonly AgentScopeKey[] = ['content:publish'];

function initialSelection(request: AgentAuthorization) {
  const sites = request.sites.length === 1 ? [request.sites[0].id] : [];
  const allowed = new Set(
    request.sites
      .filter((site) => sites.includes(site.id))
      .flatMap((site) => site.scopes),
  );
  const scopes = request.requested_scopes.filter(
    (scope) => allowed.has(scope) && !OPT_IN_SCOPES.includes(scope),
  );
  return { sites, scopes };
}

/**
 * The consent screen an AI app sends the person to: which app is asking,
 * which sites and permissions to grant, and the way back to the app.
 */
export function ConnectApp() {
  const { t } = useTranslation(['account', 'auth']);
  const { id = '' } = useParams();
  const navigate = useNavigate();
  const { logout, user } = useAuth();
  const request = useQuery({
    queryKey: ['agent-authorization', id],
    queryFn: () =>
      api.get<AgentAuthorization>(`/admin/agents/authorizations/${id}`),
    retry: false,
    staleTime: Number.POSITIVE_INFINITY,
  });

  const signOut = (
    <Button
      type="button"
      variant="ghost"
      size="sm"
      onClick={() =>
        void logout().then(() =>
          navigate(`/login?next=${encodeURIComponent(`/connect/${id}`)}`, {
            replace: true,
          }),
        )
      }
    >
      <SignOut />
      {t('auth:session.signOut')}
    </Button>
  );

  return (
    <OnboardingShell actions={signOut}>
      {request.isLoading ? (
        <p className="text-sm text-muted-foreground" role="status">
          {t('connect.loading')}
        </p>
      ) : request.isError ? (
        <OnboardingStep
          icon={<Warning />}
          title={t('connect.unusable')}
          description={
            (request.error as ApiError).code === 'agent_access_disabled'
              ? t('connect.disabled')
              : t('connect.expired')
          }
        />
      ) : request.data ? (
        <ConsentForm
          key={request.data.id}
          request={request.data}
          userEmail={user?.email}
        />
      ) : null}
    </OnboardingShell>
  );
}

function ConsentForm({
  request,
  userEmail,
}: {
  request: AgentAuthorization;
  userEmail?: string;
}) {
  const { t } = useTranslation('account');
  const [selection, setSelection] = useState(() => initialSelection(request));
  const selectedSites = request.sites.filter((site) =>
    selection.sites.includes(site.id),
  );
  const requestedScopes = request.scopes.filter((scope) =>
    request.requested_scopes.includes(scope.key),
  );
  const sitesAllowing = (scope: AgentScopeKey) =>
    selectedSites.filter((site) => site.scopes.includes(scope));

  const finish = (result: AgentRedirect) => {
    leaveApp(result.redirect_url);
  };
  const approve = useMutation({
    mutationFn: () =>
      api.post<AgentRedirect>(
        `/admin/agents/authorizations/${request.id}/approve`,
        {
          site_ids: selection.sites,
          scopes: selection.scopes.filter(
            (scope) => sitesAllowing(scope).length > 0,
          ),
        },
      ),
    onSuccess: finish,
    onError: (error: Error) => toast.error(errorMessage(error)),
  });
  const deny = useMutation({
    mutationFn: () =>
      api.post<AgentRedirect>(
        `/admin/agents/authorizations/${request.id}/deny`,
      ),
    onSuccess: finish,
    onError: (error: Error) => toast.error(errorMessage(error)),
  });
  const busy = approve.isPending || deny.isPending || approve.isSuccess;

  const toggleSite = (siteId: string, checked: boolean) =>
    setSelection((current) => ({
      ...current,
      sites: checked
        ? [...current.sites, siteId]
        : current.sites.filter((value) => value !== siteId),
    }));
  const toggleScope = (scope: AgentScopeKey, checked: boolean) =>
    setSelection((current) => ({
      ...current,
      scopes: checked
        ? [...current.scopes, scope]
        : current.scopes.filter((value) => value !== scope),
    }));

  const grantable = selection.scopes.filter(
    (scope) => sitesAllowing(scope).length > 0,
  );
  // Each site gets only the chosen permissions it allows, so a site that
  // allows none of them would be connected with nothing.
  const sitesWithoutPermissions = selectedSites.filter(
    (site) => !grantable.some((scope) => site.scopes.includes(scope)),
  );
  const canApprove =
    selection.sites.length > 0 &&
    grantable.length > 0 &&
    sitesWithoutPermissions.length === 0;

  return (
    <OnboardingStep
      icon={<Robot />}
      title={t('connect.title', { name: request.client_name })}
      description={
        <Trans
          t={t}
          i18nKey="connect.description"
          values={{
            client: request.client_host,
            account: userEmail ?? t('connect.you'),
            redirect: request.redirect_host,
          }}
          components={{
            strong: <span className="font-medium text-foreground" />,
          }}
        />
      }
    >
      {request.sites.length === 0 ? (
        <Notice tone="warning">{t('connect.noSites')}</Notice>
      ) : (
        <div className="space-y-6">
          <fieldset className="space-y-3">
            <legend className="text-sm font-medium">
              {t('connect.sites')}
            </legend>
            {request.sites.map((site) => (
              <div key={site.id} className="flex items-start gap-3">
                <Checkbox
                  id={`site-${site.id}`}
                  checked={selection.sites.includes(site.id)}
                  onCheckedChange={(checked) =>
                    toggleSite(site.id, checked === true)
                  }
                  disabled={busy}
                  className="mt-0.5"
                />
                <Label
                  htmlFor={`site-${site.id}`}
                  className="flex flex-col items-start gap-0.5 font-normal"
                >
                  <span className="font-medium">{site.name}</span>
                  <span className="text-xs text-muted-foreground">
                    {t('connect.yourRole', { role: roleLabel(site.role) })}
                  </span>
                </Label>
              </div>
            ))}
          </fieldset>

          <fieldset className="space-y-3">
            <legend className="text-sm font-medium">
              {t('connect.permissions')}
            </legend>
            {requestedScopes.map((scope) => {
              const allowing = sitesAllowing(scope.key);
              const unavailable = allowing.length === 0;
              const partial =
                !unavailable && allowing.length < selectedSites.length;
              return (
                <div key={scope.key} className="flex items-start gap-3">
                  <Checkbox
                    id={`scope-${scope.key}`}
                    checked={
                      !unavailable && selection.scopes.includes(scope.key)
                    }
                    onCheckedChange={(checked) =>
                      toggleScope(scope.key, checked === true)
                    }
                    disabled={busy || unavailable}
                    className="mt-0.5"
                  />
                  <Label
                    htmlFor={`scope-${scope.key}`}
                    className="flex flex-col items-start gap-0.5 font-normal"
                  >
                    <span className="font-medium">{scope.label}</span>
                    <span className="text-xs text-muted-foreground">
                      {scope.description}
                      {unavailable &&
                        selectedSites.length > 0 &&
                        ` ${t('connect.unavailable')}`}
                      {partial &&
                        ` ${t('connect.onlyOn', { sites: formatList(allowing.map((site) => site.name)) })}`}
                    </span>
                  </Label>
                </div>
              );
            })}
          </fieldset>

          {grantable.length > 0 && sitesWithoutPermissions.length > 0 && (
            <Notice tone="warning">
              {t('connect.sitesWithoutPermissions', {
                sites: formatList(
                  sitesWithoutPermissions.map((site) => site.name),
                ),
              })}
            </Notice>
          )}

          <Notice tone="neutral">
            <Warning aria-hidden="true" />
            <span>{t('connect.warning')}</span>
          </Notice>
        </div>
      )}

      <StepActions>
        <Button onClick={() => approve.mutate()} disabled={!canApprove || busy}>
          {approve.isPending || approve.isSuccess
            ? t('connect.connecting')
            : t('connect.allow')}
        </Button>
        <Button variant="outline" onClick={() => deny.mutate()} disabled={busy}>
          {t('connect.deny')}
        </Button>
      </StepActions>
      <p className="mt-4 text-center text-xs text-muted-foreground">
        {t('connect.expiresAt', { time: formatTime(request.expires_at) })}
      </p>
    </OnboardingStep>
  );
}
