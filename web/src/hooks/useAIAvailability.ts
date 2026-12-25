import { useSites } from './useSites';

/**
 * AI availability is a global plugin capability folded into the sites
 * bootstrap payload (`ai_available` on each site row). Deriving it from the
 * shared sites cache avoids a dedicated endpoint and an extra request; the
 * sites query is already fetched app-wide for site selection.
 */
export function useAIAvailability(siteId: string): boolean {
  const { data: sites } = useSites();
  if (!siteId) {
    return false;
  }
  return Boolean(sites?.find((site) => site.id === siteId)?.ai_available);
}
