/**
 * Leaves the dashboard for another site, such as an AI app's callback after
 * the consent screen. Kept in its own module so tests can replace it.
 */
export function leaveApp(url: string) {
  window.location.assign(url);
}
