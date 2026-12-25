import { forceCloseDatabase, IDBFactory, IDBObjectStore } from 'fake-indexeddb';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';

let proof: typeof import('./deviceProof');
let database: IDBFactory;
beforeEach(async () => {
  vi.resetModules();
  database = new IDBFactory();
  vi.stubGlobal('indexedDB', database);
  proof = await import('./deviceProof');
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});
const payload = (value: string | null) =>
  JSON.parse(
    atob(value!.split('.')[1].replaceAll('-', '+').replaceAll('_', '/')),
  );

it('shares connection and overlapping reads without caching subsequent sessions', async () => {
  const open = vi.spyOn(database, 'open');
  const key = await proof.createDeviceKey();
  await proof.persistDeviceSession(key, { id: 'one', key_thumbprint: 'one' });
  const get = vi.spyOn(IDBObjectStore.prototype, 'get');
  const values = await Promise.all(
    Array.from({ length: 8 }, () =>
      proof.createDeviceProof('GET', '/api/auth/me'),
    ),
  );
  expect(open).toHaveBeenCalledTimes(1);
  expect(get).toHaveBeenCalledTimes(1);
  expect(new Set(values.map((value) => payload(value).jti)).size).toBe(8);
  await proof.createDeviceProof('GET', '/api/auth/me');
  expect(get).toHaveBeenCalledTimes(2);
});
it('orders logout and replacement against pending reads and signing', async () => {
  const key = await proof.createDeviceKey();
  await proof.persistDeviceSession(key, { id: 'old', key_thumbprint: 'old' });
  const pending = proof.createDeviceProof('GET', '/api/auth/me');
  const clear = proof.clearDeviceSession();
  await clear;
  expect(await pending).toBeNull();
  const update = proof.persistDeviceSession(key, {
    id: 'new',
    key_thumbprint: 'new',
  });
  const next = proof.createDeviceProof('GET', '/api/auth/me');
  await update;
  expect(payload(await next).sid).toBe('new');
});
it('observes changes committed through another connection', async () => {
  const key = await proof.createDeviceKey();
  await proof.persistDeviceSession(key, { id: 'old', key_thumbprint: 'old' });
  await new Promise<void>((resolve, reject) => {
    const request = database.open('walnutcms-security', 1);
    request.onsuccess = () => {
      const tx = request.result.transaction('device-sessions', 'readwrite');
      tx.objectStore('device-sessions').delete('active');
      tx.oncomplete = () => {
        request.result.close();
        resolve();
      };
      tx.onerror = () => reject(tx.error);
    };
  });
  expect(await proof.createDeviceProof('GET', '/api/auth/me')).toBeNull();
});

it('reopens after the browser closes its connection', async () => {
  const open = vi.spyOn(database, 'open');
  const key = await proof.createDeviceKey();
  await proof.persistDeviceSession(key, { id: 'one', key_thumbprint: 'one' });
  const connection = open.mock.results[0].value.result;
  forceCloseDatabase(connection);
  await new Promise((resolve) => setTimeout(resolve, 0));
  expect(
    payload(await proof.createDeviceProof('GET', '/api/auth/me')).sid,
  ).toBe('one');
  expect(open).toHaveBeenCalledTimes(2);
});
