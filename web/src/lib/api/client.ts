import { createDeviceProof, DEVICE_PROOF_HEADER_NAME } from '@/lib/deviceProof';
import type { PaginatedResponse } from './common';

const API_BASE = '/api';

// The Go backend (internal/handlers/response) wraps successful responses as
// `{ data, meta? }` and errors as `{ error: { code, message, details? } }`.
// `request` unwraps the backend envelope. The raw-body fallback remains for
// public endpoints and older test fixtures that intentionally do not use it.
interface PaginationMeta {
  total?: number;
  limit?: number;
  offset?: number;
  hasMore?: boolean;
}

interface APIEnvelope<T> {
  data?: T;
  meta?: PaginationMeta;
}

interface APIErrorBody {
  error?: {
    code?: string;
    message?: string;
    details?: Record<string, unknown>;
  };
}

type ReauthenticationHandler = () => Promise<boolean>;

let reauthenticationHandler: ReauthenticationHandler | null = null;

export function setReauthenticationHandler(
  handler: ReauthenticationHandler | null,
) {
  reauthenticationHandler = handler;
}

let passwordChangePendingHandler: (() => void) | null = null;

export function setPasswordChangePendingHandler(handler: (() => void) | null) {
  passwordChangePendingHandler = handler;
}

// Error codes meaning the session the admin shows is out of date: it was
// revoked or expired, its permissions changed, or the account must finish a
// required step first. The admin re-reads the session when one arrives
// instead of polling for these changes.
const SESSION_RESYNC_CODES = new Set([
  'unauthorized',
  'device_proof_invalid',
  'forbidden',
  'password_change_required',
  'two_factor_setup_required',
]);

let sessionResyncHandler: (() => void) | null = null;

/** Called when a response shows the displayed session is out of date. */
export function setSessionResyncHandler(handler: (() => void) | null) {
  sessionResyncHandler = handler;
}

function isEnvelope(value: unknown): value is { data: unknown } {
  return typeof value === 'object' && value !== null && 'data' in value;
}

async function request<T>(
  endpoint: string,
  options: RequestInit = {},
): Promise<T> {
  const response = await performRequest(endpoint, options);

  if (response.status === 204) {
    return {} as T;
  }

  const json: unknown = await response.json();
  return (isEnvelope(json) ? json.data : json) as T;
}

async function requestPaginated<T>(
  endpoint: string,
  options: RequestInit = {},
): Promise<PaginatedResponse<T>> {
  const response = await performRequest(endpoint, options);
  const json = (await response.json()) as APIEnvelope<T[]>;

  const items = Array.isArray(json?.data) ? json.data : [];
  const meta = json?.meta ?? {};

  // Meta fields are omitted by the backend when zero (Go `omitempty`), so each
  // falls back to a sensible default derived from the returned page.
  return {
    items,
    total: meta.total ?? items.length,
    limit: meta.limit ?? items.length,
    offset: meta.offset ?? 0,
    hasMore: meta.hasMore ?? false,
  };
}

async function performRequest(
  endpoint: string,
  options: RequestInit = {},
  allowReauthentication = true,
): Promise<Response> {
  const headers = new Headers(options.headers);

  if (!(options.body instanceof FormData)) {
    headers.set('Content-Type', 'application/json');
  }
  const method = (options.method ?? 'GET').toUpperCase();
  const proof = await createDeviceProof(method, `${API_BASE}${endpoint}`);
  if (proof) {
    headers.set(DEVICE_PROOF_HEADER_NAME, proof);
  }

  const response = await fetch(`${API_BASE}${endpoint}`, {
    ...options,
    headers,
    credentials: 'include',
  });

  if (!response.ok && allowReauthentication && reauthenticationHandler) {
    const error = await parseError(response.clone());
    if (error.code === 'reauthentication_required') {
      const confirmed = await reauthenticationHandler();
      if (confirmed) {
        return performRequest(endpoint, options, false);
      }
    }
  }

  if (!response.ok) {
    const error = await parseError(response);
    if (error.code === 'password_change_pending')
      passwordChangePendingHandler?.();
    if (SESSION_RESYNC_CODES.has(error.code)) sessionResyncHandler?.();
    throw error;
  }

  return response;
}

/** Shape of every error thrown for a non-2xx API response. */
export type ApiError = Error & {
  status: number;
  code: string;
  details?: Record<string, unknown>;
};

async function parseError(response: Response): Promise<ApiError> {
  const body = await response.text();
  let message = response.statusText;
  let code = 'unknown_error';
  let details: Record<string, unknown> | undefined;

  try {
    const parsed = JSON.parse(body) as APIErrorBody;
    message = parsed.error?.message || message;
    code = parsed.error?.code || code;
    details = parsed.error?.details;
  } catch {
    // Non-JSON failure (proxy/gateway error, plain text): surface the raw body.
    message = body || message;
  }

  return Object.assign(new Error(message), {
    status: response.status,
    code,
    ...(details ? { details } : {}),
  });
}

export const api = {
  get: <T>(endpoint: string, options?: RequestInit) =>
    request<T>(endpoint, options),
  getPaginated: <T>(endpoint: string, options?: RequestInit) =>
    requestPaginated<T>(endpoint, options),
  post: <T>(endpoint: string, data?: unknown) =>
    request<T>(endpoint, {
      method: 'POST',
      body: data ? JSON.stringify(data) : undefined,
    }),
  put: <T>(endpoint: string, data: unknown) =>
    request<T>(endpoint, { method: 'PUT', body: JSON.stringify(data) }),
  patch: <T>(endpoint: string, data: unknown) =>
    request<T>(endpoint, { method: 'PATCH', body: JSON.stringify(data) }),
  /** Loads a file the server builds, such as an export. */
  download: async (endpoint: string): Promise<Blob> =>
    (await performRequest(endpoint)).blob(),
  delete: <T>(endpoint: string) => request<T>(endpoint, { method: 'DELETE' }),
  deleteWithBody: <T>(endpoint: string, data: unknown) =>
    request<T>(endpoint, { method: 'DELETE', body: JSON.stringify(data) }),
  upload: <T>(
    endpoint: string,
    formData: FormData,
    method: 'POST' | 'PUT' = 'POST',
  ) => request<T>(endpoint, { method, body: formData }),
};

export function adminUrl(siteId: string, path: string): string {
  return `/admin/${siteId}${path}`;
}

type QueryValue = string | number | boolean | null | undefined;

/**
 * Appends the non-empty params to `path` as a query string. A list repeats its
 * parameter.
 */
export function withQuery(
  path: string,
  params: Record<string, QueryValue | readonly QueryValue[]>,
): string {
  const search = new URLSearchParams();
  for (const [key, values] of Object.entries(params)) {
    for (const value of [values].flat()) {
      if (value === undefined || value === null || value === '') continue;
      search.append(key, String(value));
    }
  }
  const query = search.toString();
  return query ? `${path}?${query}` : path;
}
