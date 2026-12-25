const isApplePlatform =
  typeof navigator !== 'undefined' &&
  /Mac|iPhone|iPad|iPod/.test(navigator.userAgent);

const APPLE_KEY_SYMBOLS: Record<string, string> = {
  Mod: '⌘',
  Shift: '⇧',
  Alt: '⌥',
};

/**
 * Formats a `Mod+Shift+K` style shortcut for display, using the platform's
 * conventions: `⌘⇧K` on Apple devices and `Ctrl+Shift+K` elsewhere.
 */
export function formatShortcut(shortcut: string): string {
  const keys = shortcut.split('+');
  if (isApplePlatform) {
    return keys.map((key) => APPLE_KEY_SYMBOLS[key] ?? key).join('');
  }
  return keys.map((key) => (key === 'Mod' ? 'Ctrl' : key)).join('+');
}

/** True when the platform's primary shortcut modifier is held. */
export function isModKey(event: KeyboardEvent): boolean {
  return isApplePlatform ? event.metaKey : event.ctrlKey;
}
