const DB_NAME = 'walnutcms-security';
const STORE_NAME = 'device-sessions';
const ACTIVE_KEY = 'active';

export const DEVICE_PROOF_HEADER_NAME = 'X-CMS-Device-Proof';

export interface DevicePublicJWK {
  kty: 'EC';
  crv: 'P-256';
  x: string;
  y: string;
}

export interface PendingDeviceKey {
  privateKey: CryptoKey;
  publicKey: DevicePublicJWK;
}

interface StoredDeviceSession {
  key: typeof ACTIVE_KEY;
  sessionId: string;
  keyThumbprint: string;
  privateKey: CryptoKey;
}

let testMemorySession: StoredDeviceSession | null = null;

function shouldUseTestMemoryStore(): boolean {
  return import.meta.env.MODE === 'test' && typeof indexedDB === 'undefined';
}

function encodeBase64URL(value: ArrayBuffer | Uint8Array): string {
  const bytes = value instanceof Uint8Array ? value : new Uint8Array(value);
  let binary = '';
  for (const byte of bytes) binary += String.fromCharCode(byte);
  return btoa(binary)
    .replaceAll('+', '-')
    .replaceAll('/', '_')
    .replace(/=+$/u, '');
}

function encodeJSON(value: unknown): string {
  return encodeBase64URL(
    new TextEncoder().encode(JSON.stringify(value)) as Uint8Array,
  );
}

let databasePromise: Promise<IDBDatabase> | null = null;
let operations: Promise<unknown> = Promise.resolve();
let pendingRead: Promise<StoredDeviceSession | null> | null = null;
let sessionGeneration = 0;

function openDatabase(): Promise<IDBDatabase> {
  if (databasePromise) return databasePromise;
  const promise = new Promise<IDBDatabase>((resolve, reject) => {
    const request = indexedDB.open(DB_NAME, 1);
    request.onupgradeneeded = () => {
      if (!request.result.objectStoreNames.contains(STORE_NAME)) {
        request.result.createObjectStore(STORE_NAME, { keyPath: 'key' });
      }
    };
    request.onsuccess = () => {
      const database = request.result;
      const reset = () => {
        database.close();
        if (databasePromise === promise) databasePromise = null;
      };
      database.onversionchange = reset;
      database.onclose = reset;
      resolve(database);
    };
    request.onerror = () => reject(request.error);
  });
  databasePromise = promise;
  void promise.catch(() => {
    if (databasePromise === promise) databasePromise = null;
  });
  return promise;
}

function enqueue<T>(operation: () => Promise<T>): Promise<T> {
  const result = operations.then(operation);
  operations = result.catch(() => undefined);
  return result;
}

async function sessionTransaction(
  mode: IDBTransactionMode,
  session?: StoredDeviceSession | null,
): Promise<StoredDeviceSession | null> {
  const database = await openDatabase();
  try {
    return await new Promise((resolve, reject) => {
      const transaction = database.transaction(STORE_NAME, mode);
      const store = transaction.objectStore(STORE_NAME);
      const request =
        mode === 'readonly'
          ? store.get(ACTIVE_KEY)
          : session
            ? store.put(session)
            : store.delete(ACTIVE_KEY);
      transaction.oncomplete = () =>
        resolve(mode === 'readonly' ? (request.result ?? null) : null);
      transaction.onerror = () => reject(transaction.error);
      transaction.onabort = () => reject(transaction.error);
    });
  } catch (error) {
    database.close();
    databasePromise = null;
    throw error;
  }
}

function readActiveSession(): Promise<StoredDeviceSession | null> {
  if (shouldUseTestMemoryStore()) return Promise.resolve(testMemorySession);
  if (pendingRead) return pendingRead;
  const result = enqueue(() => sessionTransaction('readonly'));
  pendingRead = result;
  void result
    .finally(() => {
      if (pendingRead === result) pendingRead = null;
    })
    .catch(() => undefined);
  return result;
}

function writeActiveSession(
  session: StoredDeviceSession | null,
): Promise<void> {
  sessionGeneration++;
  pendingRead = null;
  if (shouldUseTestMemoryStore()) {
    testMemorySession = session;
    return Promise.resolve();
  }
  return enqueue(async () => {
    await sessionTransaction('readwrite', session);
  });
}

export async function createDeviceKey(): Promise<PendingDeviceKey> {
  const pair = (await crypto.subtle.generateKey(
    { name: 'ECDSA', namedCurve: 'P-256' },
    false,
    ['sign', 'verify'],
  )) as CryptoKeyPair;
  const exported = (await crypto.subtle.exportKey(
    'jwk',
    pair.publicKey,
  )) as JsonWebKey;
  if (
    exported.kty !== 'EC' ||
    exported.crv !== 'P-256' ||
    !exported.x ||
    !exported.y
  ) {
    throw new Error('Browser generated an unsupported device key');
  }
  return {
    privateKey: pair.privateKey,
    publicKey: {
      kty: 'EC',
      crv: 'P-256',
      x: exported.x,
      y: exported.y,
    },
  };
}

export async function persistDeviceSession(
  pending: PendingDeviceKey,
  session: { id: string; key_thumbprint: string },
): Promise<void> {
  await writeActiveSession({
    key: ACTIVE_KEY,
    sessionId: session.id,
    keyThumbprint: session.key_thumbprint,
    privateKey: pending.privateKey,
  });
}

export async function clearDeviceSession(): Promise<void> {
  await writeActiveSession(null);
}

export async function createDeviceProof(
  method: string,
  requestTarget: string,
): Promise<string | null> {
  const generation = sessionGeneration;
  const session = await readActiveSession();
  if (generation !== sessionGeneration)
    return createDeviceProof(method, requestTarget);
  if (!session) return null;

  const header = encodeJSON({
    typ: 'cms-device-proof+jwt',
    alg: 'ES256',
    kid: session.keyThumbprint,
  });
  const payload = encodeJSON({
    sid: session.sessionId,
    jti: crypto.randomUUID(),
    iat: Math.floor(Date.now() / 1000),
    m: method.toUpperCase(),
    u: requestTarget,
  });
  const signingInput = `${header}.${payload}`;
  const signature = await crypto.subtle.sign(
    { name: 'ECDSA', hash: 'SHA-256' },
    session.privateKey,
    new TextEncoder().encode(signingInput),
  );
  if (generation !== sessionGeneration)
    return createDeviceProof(method, requestTarget);
  return `${signingInput}.${encodeBase64URL(signature)}`;
}
