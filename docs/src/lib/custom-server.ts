import { useSyncExternalStore } from 'react';

const storageKey = 'walnutcms-docs-server-url';
const listeners = new Set<() => void>();

// undefined until the saved value has been read. Keeping it in memory also lets
// the setting work for the page visit when browser storage is unavailable.
let current: string | null | undefined;

/** Returns the URL in the form requests are built from, or null if it cannot be a server URL. */
export function normalizeServerUrl(value: string): string | null {
  let url: URL;
  try {
    url = new URL(value.trim());
  } catch {
    return null;
  }

  if (url.protocol !== 'http:' && url.protocol !== 'https:') return null;
  // Endpoint paths are appended to the URL, and browsers refuse to fetch one with credentials.
  if (url.search || url.hash || url.username || url.password) return null;

  return url.href.replace(/\/+$/, '');
}

function getSnapshot(): string | null {
  if (current === undefined) {
    try {
      current = normalizeServerUrl(localStorage.getItem(storageKey) ?? '');
    } catch {
      current = null;
    }
  }
  return current;
}

function subscribe(listener: () => void) {
  function onStorage(event: StorageEvent) {
    // A null key means another tab cleared all storage.
    if (event.key !== storageKey && event.key !== null) return;
    current = undefined;
    listener();
  }

  listeners.add(listener);
  window.addEventListener('storage', onStorage);
  return () => {
    listeners.delete(listener);
    window.removeEventListener('storage', onStorage);
  };
}

/** Saves a normalized server URL for every endpoint page, or null to go back to the contract's server. */
export function setCustomServer(url: string | null) {
  current = url;
  try {
    if (url === null) localStorage.removeItem(storageKey);
    else localStorage.setItem(storageKey, url);
  } catch {
    // Storage is blocked, so the choice lasts until the page is reloaded.
  }
  for (const listener of listeners) listener();
}

export function useCustomServer() {
  return useSyncExternalStore(subscribe, getSnapshot, () => null);
}
