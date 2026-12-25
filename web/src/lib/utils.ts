import { type ClassValue, clsx } from 'clsx';
import { twMerge } from 'tailwind-merge';
import { i18n } from '@/i18n';

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}

// Schemes safe to embed in editor content. Anything else (notably
// `javascript:`, `data:`, `vbscript:`) is rejected to prevent stored XSS when
// the saved document is later rendered to HTML on the public site.
const SAFE_URL_SCHEMES = new Set(['http:', 'https:', 'mailto:', 'tel:']);

/**
 * Returns a normalized URL if it is safe to store as a link/image target,
 * otherwise `null`. Relative URLs (no scheme) and fragment/anchor links are
 * allowed; absolute URLs must use an allowlisted scheme.
 */
export function sanitizeUrl(input: string): string | null {
  const trimmed = input.trim();
  if (!trimmed) return null;

  // Relative paths, anchors and query-only links carry no scheme and are safe.
  if (/^(\/|\.|#|\?)/.test(trimmed)) return trimmed;

  try {
    // The URL parser normalizes obfuscation tricks (embedded tabs/newlines,
    // leading whitespace) before exposing `protocol`, so a scheme check here
    // catches `javascript:`, `data:`, `vbscript:`, etc.
    const url = new URL(trimmed);
    return SAFE_URL_SCHEMES.has(url.protocol.toLowerCase()) ? url.href : null;
  } catch {
    // Not parseable as an absolute URL: treat as a relative reference.
    return trimmed;
  }
}

/**
 * The message to show for a thrown error. API errors with a stable code that
 * the `errors` catalog words use the catalog text, interpolated with the
 * error's details; other errors keep their own message, which for API errors
 * is the server's. Anything that is not an `Error` shows `fallback`, or a
 * generic message.
 */
export function errorMessage(error: unknown, fallback?: string): string {
  if (!(error instanceof Error)) return fallback ?? i18n.t('errors:unexpected');
  const code = (error as { code?: unknown }).code;
  if (typeof code === 'string') {
    const key = `errors:codes.${code}`;
    if (i18n.exists(key)) {
      const details = (error as { details?: Record<string, unknown> }).details;
      return i18n.t(key as never, details ?? {}) as string;
    }
  }
  // fetch rejects with a TypeError when the server can't be reached.
  if (error instanceof TypeError && error.message === 'Failed to fetch') {
    return i18n.t('errors:network');
  }
  return error.message;
}

/**
 * The in-app path to return to after signing in, from a `next` query value.
 * Only same-origin paths are accepted, so a crafted link cannot send the
 * person to another site.
 */
export function safeReturnPath(next: string | null | undefined): string {
  if (!next || !next.startsWith('/') || next.startsWith('//')) return '/';
  const hasControl = [...next].some((char) => char.charCodeAt(0) < 0x20);
  if (next.includes('\\') || hasControl) return '/';
  return next;
}
