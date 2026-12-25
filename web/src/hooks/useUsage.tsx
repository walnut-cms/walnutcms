import { useQuery } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { toast } from 'sonner';
import { UsageList } from '@/components/content/UsageList';
import { useAuth } from '@/contexts/AuthContext';
import {
  adminUrl,
  api,
  hasPermission,
  type Usage,
  type UsageEntry,
  withQuery,
} from '@/lib/api';
import type {
  ConfirmDeleteOptions,
  useConfirmDelete,
} from './useConfirmDelete';
import { useSelectedSite } from './useSites';

export type UsageKind = 'assets' | 'content';

const USAGE_PATH: Record<UsageKind, string> = {
  assets: '/assets/usage',
  content: '/content-usage',
};
/** The most ids the server answers for at once. */
const IDS_PER_REQUEST = 100;

async function fetchUsage(
  siteId: string,
  kind: UsageKind,
  ids: string[],
  signal?: AbortSignal,
): Promise<Usage> {
  const usedIds: string[] = [];
  const entries = new Map<string, UsageEntry>();
  let unlisted = 0;
  for (let start = 0; start < ids.length; start += IDS_PER_REQUEST) {
    const part = await api.get<Usage>(
      withQuery(adminUrl(siteId, USAGE_PATH[kind]), {
        ids: ids.slice(start, start + IDS_PER_REQUEST).join(','),
      }),
      { signal },
    );
    usedIds.push(...part.used_ids);
    for (const entry of part.entries) entries.set(entry.id, entry);
    unlisted += part.total - part.entries.length;
  }
  return {
    used_ids: usedIds,
    total: entries.size + unlisted,
    entries: [...entries.values()],
  };
}

export function useUsage(siteId: string, kind: UsageKind, id: string) {
  const { isAuthenticated } = useAuth();
  return useQuery({
    queryKey: ['usage', siteId, kind, id],
    queryFn: ({ signal }) => fetchUsage(siteId, kind, [id], signal),
    enabled: Boolean(siteId && id) && isAuthenticated,
    // Any save on the site can change the answer.
    staleTime: 0,
  });
}

/**
 * Asks before removing something, naming the entries that use it. Being in
 * use never blocks a removal by itself; only a role without the permission to
 * delete what is in use is stopped, as the server would.
 */
export function useUsageConfirm(
  kind: UsageKind,
  confirmDelete: ReturnType<typeof useConfirmDelete>['confirmDelete'],
) {
  const { t } = useTranslation(['common', 'content']);
  const { siteId, site } = useSelectedSite();
  const mayDeleteInUse = hasPermission(site, `${kind}:delete_in_use`);

  const lookUp = async (ids: string[]) => {
    try {
      return await fetchUsage(siteId, kind, ids);
    } catch {
      return null;
    }
  };

  /** What to show under the question; null means the lookup failed. */
  const describe = (usage: Usage | null, count: number) => {
    if (!usage) return t('usage.unknown');
    if (usage.used_ids.length === 0) return undefined;
    return (
      <>
        <p className="font-medium">
          {count === 1
            ? t('usage.usedIn', { count: usage.total })
            : t('usage.someUsed', { count: usage.used_ids.length })}
        </p>
        <UsageList usage={usage} />
      </>
    );
  };

  /** Always asks, and lists what uses the items when anything does. */
  const confirmDeletion = async (
    ids: string[],
    options: ConfirmDeleteOptions,
  ): Promise<boolean> => {
    const usage = await lookUp(ids);
    if (usage?.used_ids.length && !mayDeleteInUse) {
      toast.error(t('usage.notAllowed'));
      return false;
    }
    return confirmDelete({
      ...options,
      details: describe(usage, ids.length),
    });
  };

  /**
   * Archiving can be undone, so by default it asks only when other entries
   * point at the archived ones and would stop showing them, or when that
   * could not be checked.
   */
  const confirmArchive = async (
    ids: string[],
    { title, always }: { title: string; always?: { description: string } },
  ): Promise<boolean> => {
    const usage = await lookUp(ids);
    if (usage?.used_ids.length === 0 && !always) return true;
    return confirmDelete({
      title,
      description:
        always?.description ??
        t(usage ? 'usage.archiveHint' : 'content:list.archiveHint'),
      confirmLabel: t('usage.archive'),
      variant: 'default',
      details: describe(usage, ids.length),
    });
  };

  return { confirmDeletion, confirmArchive };
}
