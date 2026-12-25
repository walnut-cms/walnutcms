import { afterEach, describe, expect, it } from 'vitest';
import {
  clearDeviceSession,
  createDeviceKey,
  createDeviceProof,
  persistDeviceSession,
} from './deviceProof';

function decodeSegment(value: string): Record<string, unknown> {
  const normalized = value.replaceAll('-', '+').replaceAll('_', '/');
  const padding = '='.repeat((4 - (normalized.length % 4)) % 4);
  return JSON.parse(atob(normalized + padding)) as Record<string, unknown>;
}

describe('device proof', () => {
  afterEach(async () => {
    await clearDeviceSession();
  });

  it('signs the method, target, and session with a non-extractable key', async () => {
    const key = await createDeviceKey();
    expect(key.privateKey.extractable).toBe(false);
    await persistDeviceSession(key, {
      id: 'session-1',
      key_thumbprint: 'thumbprint-1',
    });

    const proof = await createDeviceProof(
      'POST',
      '/api/admin/sites?include=details',
    );
    expect(proof).not.toBeNull();
    const [encodedHeader, encodedPayload, signature] = proof?.split('.') ?? [];
    expect(signature).toBeTruthy();
    expect(decodeSegment(encodedHeader)).toMatchObject({
      typ: 'cms-device-proof+jwt',
      alg: 'ES256',
      kid: 'thumbprint-1',
    });
    expect(decodeSegment(encodedPayload)).toMatchObject({
      sid: 'session-1',
      m: 'POST',
      u: '/api/admin/sites?include=details',
    });
  });

  it('does not sign when no device session is stored', async () => {
    await clearDeviceSession();
    await expect(createDeviceProof('GET', '/api/auth/me')).resolves.toBeNull();
  });
});
