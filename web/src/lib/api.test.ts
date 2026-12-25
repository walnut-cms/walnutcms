import { afterEach, describe, expect, it, vi } from 'vitest';
import { api, setReauthenticationHandler } from './api';

describe('api client', () => {
  afterEach(() => {
    setReauthenticationHandler(null);
    vi.restoreAllMocks();
  });

  it('unwraps data payloads for get requests', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(JSON.stringify({ data: { id: 'site-1' } }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      }),
    );

    await expect(api.get<{ id: string }>('/admin/sites')).resolves.toEqual({
      id: 'site-1',
    });
  });

  it('normalizes paginated payloads', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(
        JSON.stringify({
          data: [{ id: 'post-1' }],
          meta: {
            total: 1,
            limit: 20,
            offset: 0,
            hasMore: false,
          },
        }),
        {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        },
      ),
    );

    await expect(
      api.getPaginated<{ id: string }>('/admin/site-1/content/article'),
    ).resolves.toEqual({
      items: [{ id: 'post-1' }],
      total: 1,
      limit: 20,
      offset: 0,
      hasMore: false,
    });
  });

  it('maps nested error payloads into thrown errors', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(
        JSON.stringify({
          error: {
            code: 'invalid_credentials',
            message: 'Invalid email or password',
          },
        }),
        {
          status: 401,
          statusText: 'Unauthorized',
          headers: { 'Content-Type': 'application/json' },
        },
      ),
    );

    await expect(api.get('/auth/me')).rejects.toMatchObject({
      message: 'Invalid email or password',
      code: 'invalid_credentials',
    });
  });

  it('falls back to raw text for non-json failures', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response('plain failure', {
        status: 500,
        statusText: 'Internal Server Error',
      }),
    );

    await expect(api.get('/auth/me')).rejects.toMatchObject({
      message: 'plain failure',
      code: 'unknown_error',
    });
  });

  it('confirms the current session and retries a sensitive request once', async () => {
    const fetchMock = vi
      .spyOn(globalThis, 'fetch')
      .mockResolvedValueOnce(
        new Response(
          JSON.stringify({
            error: {
              code: 'reauthentication_required',
              message: 'Confirm your password to continue',
            },
          }),
          { status: 403, headers: { 'Content-Type': 'application/json' } },
        ),
      )
      .mockResolvedValueOnce(
        new Response(JSON.stringify({ data: { updated: true } }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      );
    const confirm = vi.fn().mockResolvedValue(true);
    setReauthenticationHandler(confirm);

    await expect(
      api.put<{ updated: boolean }>('/admin/users/user-1', {
        role: 'editor',
      }),
    ).resolves.toEqual({ updated: true });
    expect(confirm).toHaveBeenCalledOnce();
    expect(fetchMock).toHaveBeenCalledTimes(2);
  });
});
