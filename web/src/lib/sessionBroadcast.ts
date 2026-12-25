// Tabs of one browser share the session cookie and device key, so a sign-in
// or sign-out in one tab changes the session every other tab is using. Tabs
// tell each other when that happens instead of polling the server for it.

export const SESSION_CHANNEL_NAME = 'cms-session';

const SESSION_CHANGED = 'session-changed';

let channel: BroadcastChannel | null = null;
const listeners = new Set<() => void>();

function openChannel(): BroadcastChannel | null {
  if (channel || typeof BroadcastChannel === 'undefined') return channel;
  channel = new BroadcastChannel(SESSION_CHANNEL_NAME);
  channel.onmessage = (event: MessageEvent) => {
    if (event.data !== SESSION_CHANGED) return;
    for (const listener of listeners) listener();
  };
  return channel;
}

/** Tells the other tabs that this tab signed in, out, or as someone else. */
export function announceSessionChange() {
  // A channel never receives its own messages, so this tab is not notified.
  openChannel()?.postMessage(SESSION_CHANGED);
}

export function onSessionChangedElsewhere(listener: () => void): () => void {
  listeners.add(listener);
  openChannel();
  return () => {
    listeners.delete(listener);
    if (listeners.size === 0) {
      channel?.close();
      channel = null;
    }
  };
}
