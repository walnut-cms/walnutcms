import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { Badge } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { useConfirmDelete } from '@/hooks/useConfirmDelete';
import { i18n } from '@/i18n';
import { type AgentConnection, type AgentScopeKey, api } from '@/lib/api';
import { formatDate, formatDateTime } from '@/lib/format';
import { cn, errorMessage } from '@/lib/utils';

type ConnectionScope = 'mine' | 'all';

const endpoints: Record<ConnectionScope, string> = {
  mine: '/admin/agents/connections',
  all: '/admin/agents/all-connections',
};

export const agentConnectionsQueryKey = (scope: ConnectionScope) =>
  ['agent-connections', scope] as const;

function connectionStatus(connection: AgentConnection) {
  const t = i18n.getFixedT(null, 'account');
  if (connection.revoked_at) {
    const date = formatDate(connection.revoked_at);
    return connection.revoked_reason
      ? t('apps.disconnectedReason', {
          date,
          reason: connection.revoked_reason,
        })
      : t('apps.disconnected', { date });
  }
  if (new Date(connection.expires_at).getTime() <= Date.now()) {
    return t('apps.expired', { date: formatDate(connection.expires_at) });
  }
  const lastUsed = connection.last_used_at
    ? t('apps.lastUsed', { date: formatDateTime(connection.last_used_at) })
    : t('apps.notUsed');
  return t('apps.status', {
    lastUsed,
    ends: formatDate(connection.expires_at),
  });
}

function sameScopesOnEverySite(connection: AgentConnection) {
  const [first, ...rest] = connection.sites;
  const key = (scopes: AgentScopeKey[]) => [...scopes].sort().join(' ');
  return rest.every((site) => key(site.scopes) === key(first?.scopes ?? []));
}

function ScopeBadges({ scopes }: { scopes: AgentScopeKey[] }) {
  return (
    <div className="flex flex-wrap gap-1">
      {scopes.map((scopeKey) => (
        <Badge
          key={scopeKey}
          variant="outline"
          className="font-mono text-[11px]"
        >
          {scopeKey}
        </Badge>
      ))}
    </div>
  );
}

/**
 * AI apps connected over MCP, with a Disconnect action. `mine` lists the
 * signed-in user's apps, including ended ones; `all` lists every user's
 * active apps for administrators. Unframed, the rows sit directly inside a
 * settings group's frame.
 */
export function AgentConnections({
  scope,
  emptyText,
  framed = true,
}: {
  scope: ConnectionScope;
  emptyText: string;
  framed?: boolean;
}) {
  const { t } = useTranslation('account');
  const queryClient = useQueryClient();
  const { confirmDelete, dialog } = useConfirmDelete();
  const { data: connections = [], isLoading } = useQuery({
    queryKey: agentConnectionsQueryKey(scope),
    queryFn: () => api.get<AgentConnection[]>(endpoints[scope]),
  });
  const revoke = useMutation({
    mutationFn: (id: string) => api.delete(`${endpoints[scope]}/${id}`),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['agent-connections'] });
      toast.success(t('apps.disconnectedToast'));
    },
    onError: (error: Error) => toast.error(errorMessage(error)),
  });

  const messageClass = cn(
    'text-sm text-muted-foreground',
    !framed && 'px-5 py-4 sm:px-6',
  );
  if (isLoading) {
    return (
      <p className={messageClass} role="status">
        {t('apps.loading')}
      </p>
    );
  }
  if (connections.length === 0) {
    return <p className={messageClass}>{emptyText}</p>;
  }

  return (
    <>
      <ul
        aria-label={t('apps.listLabel')}
        className={cn('divide-y divide-border', framed && 'rounded-md border')}
      >
        {connections.map((connection) => {
          const active =
            !connection.revoked_at &&
            new Date(connection.expires_at).getTime() > Date.now();
          return (
            <li
              key={connection.id}
              className={cn(
                'flex items-start justify-between gap-4',
                framed ? 'p-4' : 'px-5 py-3.5 sm:px-6',
              )}
            >
              <div className="min-w-0 space-y-1.5">
                <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                  <p className="truncate text-sm font-medium">
                    {connection.client_name}
                  </p>
                  <span className="truncate text-xs text-muted-foreground">
                    {connection.client_host}
                  </span>
                </div>
                {connection.user_email && (
                  <p className="text-xs text-muted-foreground">
                    {t('apps.connectedBy', { email: connection.user_email })}
                  </p>
                )}
                {sameScopesOnEverySite(connection) ? (
                  <>
                    <p className="text-xs text-muted-foreground">
                      {connection.sites
                        .map((site) => site.name || site.id)
                        .join(', ')}
                    </p>
                    <ScopeBadges scopes={connection.scopes} />
                  </>
                ) : (
                  connection.sites.map((site) => (
                    <div key={site.id} className="space-y-1">
                      <p className="text-xs text-muted-foreground">
                        {site.name || site.id}
                      </p>
                      <ScopeBadges scopes={site.scopes} />
                    </div>
                  ))
                )}
                <p className="text-xs text-muted-foreground">
                  {connectionStatus(connection)}
                </p>
              </div>
              {active && (
                <Button
                  size="sm"
                  variant="outline"
                  disabled={revoke.isPending}
                  onClick={async () => {
                    const confirmed = await confirmDelete({
                      title: t('apps.disconnectTitle', {
                        name: connection.client_name,
                      }),
                      description: t('apps.disconnectDescription'),
                      confirmLabel: t('apps.disconnect'),
                    });
                    if (confirmed) revoke.mutate(connection.id);
                  }}
                >
                  {t('apps.disconnect')}
                </Button>
              )}
            </li>
          );
        })}
      </ul>
      {dialog}
    </>
  );
}
