import { useSyncExternalStore } from 'react';

/**
 * Below the workspace shell's `lg` breakpoint, where the sidebar becomes a
 * drawer and the editor stacks its controls. Uses rem like Tailwind, so it
 * follows the browser's font size and zoom.
 */
export const COMPACT_LAYOUT_QUERY = '(width < 64rem)';

function subscribe(notify: () => void) {
  const media = window.matchMedia(COMPACT_LAYOUT_QUERY);
  media.addEventListener('change', notify);
  return () => media.removeEventListener('change', notify);
}

const isCompact = () => window.matchMedia(COMPACT_LAYOUT_QUERY).matches;

export function useCompactLayout() {
  return useSyncExternalStore(subscribe, isCompact);
}
