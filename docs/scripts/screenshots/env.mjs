// Disposable environment for documentation screenshots: throwaway PostgreSQL and
// MinIO containers plus the current working tree's API and dashboard on spare
// ports. It never reads the repository .env or touches a development database.
import { execFile, spawn } from 'node:child_process';
import { randomBytes } from 'node:crypto';
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { tmpdir } from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { promisify } from 'node:util';
import { sites } from './demo-content.mjs';

const run = promisify(execFile);

export const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../../..');
export const webDir = path.join(repoRoot, 'web');
export const workDir = path.join(tmpdir(), 'walnut-docs-screenshots');
export const statePath = path.join(workDir, 'state.json');

export const ports = { postgres: 55432, minio: 55900, api: 55080, web: 55173 };
export const urls = {
  api: `http://127.0.0.1:${ports.api}`,
  web: `http://localhost:${ports.web}`,
  minio: `http://localhost:${ports.minio}`,
};
export const minioCredentials = { accessKey: 'walnutdocs', secretKey: 'walnutdocs-demo-secret' };
export const owner = {
  email: 'maya.okafor@example.com',
  name: 'Maya Okafor',
  password: 'demo-screenshots-only-1',
};

const containers = { postgres: 'walnut-docs-postgres', minio: 'walnut-docs-minio' };
const database = 'walnut_docs';
const databaseUrl = `postgres://postgres:postgres@127.0.0.1:${ports.postgres}/${database}?sslmode=disable`;
export const buckets = sites.map((site) => site.bucket);
// Backups go to their own bucket, which stays private.
export const backupBucket = 'walnut-docs-backups';

const appEnv = () => ({
  ...process.env,
  ENV: 'development',
  PORT: String(ports.api),
  BIND_ADDRESS: '127.0.0.1',
  WORKER_HEALTH_PORT: String(ports.api + 1),
  DATABASE_URL: databaseUrl,
  JWT_SECRET: randomBytes(32).toString('hex'),
  APP_ENCRYPTION_KEY: randomBytes(32).toString('hex'),
  APP_URL: urls.web,
  PLUGIN_DIR: path.join(workDir, 'plugins'),
  AUDIT_SPOOL_DIR: path.join(workDir, 'audit-spool'),
  // The demo shows an email setup but must never reach a real provider.
  AWS_ENDPOINT_URL_SESV2: 'http://127.0.0.1:9',
});

async function docker(...args) {
  return run('docker', args, { maxBuffer: 10 * 1024 * 1024 });
}

export async function psql(sql) {
  const { stdout } = await docker(
    'exec', containers.postgres, 'psql', '-U', 'postgres', '-d', database,
    '-v', 'ON_ERROR_STOP=1', '-At', '-c', sql,
  );
  return stdout.trim();
}

async function waitFor(label, check, timeoutMs = 120_000) {
  const deadline = Date.now() + timeoutMs;
  let last;
  while (Date.now() < deadline) {
    try {
      if (await check()) return;
    } catch (error) {
      last = error;
    }
    await new Promise((resolve) => setTimeout(resolve, 500));
  }
  throw new Error(`Timed out waiting for ${label}${last ? `: ${last.message}` : ''}`);
}

async function removeContainers() {
  await Promise.all(
    Object.values(containers).map((name) => docker('rm', '-f', '-v', name).catch(() => undefined)),
  );
}

async function startContainers() {
  await removeContainers();
  await docker(
    'run', '-d', '--name', containers.postgres,
    '-e', 'POSTGRES_PASSWORD=postgres', '-e', `POSTGRES_DB=${database}`,
    '-p', `127.0.0.1:${ports.postgres}:5432`, 'postgres:17-alpine',
  );
  await docker(
    'run', '-d', '--name', containers.minio,
    '-e', `MINIO_ROOT_USER=${minioCredentials.accessKey}`,
    '-e', `MINIO_ROOT_PASSWORD=${minioCredentials.secretKey}`,
    '-p', `127.0.0.1:${ports.minio}:9000`, 'minio/minio:latest', 'server', '/data',
  );
  await waitFor('PostgreSQL', async () => {
    await docker('exec', containers.postgres, 'pg_isready', '-U', 'postgres', '-d', database);
    await psql('SELECT 1');
    return true;
  });
  await waitFor('MinIO', async () => (await fetch(`${urls.minio}/minio/health/ready`)).ok);
  const mc = async (...args) => docker('exec', containers.minio, 'mc', ...args);
  await mc('alias', 'set', 'local', 'http://127.0.0.1:9000', minioCredentials.accessKey, minioCredentials.secretKey);
  for (const bucket of buckets) {
    await mc('mb', `local/${bucket}`);
    await mc('anonymous', 'set', 'download', `local/${bucket}`);
  }
  await mc('mb', `local/${backupBucket}`);
}

const serverBinary = () =>
  path.join(workDir, process.platform === 'win32' ? 'walnut-docs-server.exe' : 'walnut-docs-server');

export async function serverCommand(...args) {
  const env = JSON.parse(readFileSync(statePath, 'utf8')).env;
  const { stdout } = await run(serverBinary(), args, {
    cwd: workDir,
    env: { ...process.env, ...env },
    timeout: 180_000,
  });
  return stdout.trim();
}

export async function up() {
  mkdirSync(workDir, { recursive: true });
  await startContainers();

  console.log('Building the API from the working tree...');
  await run('go', ['build', '-o', serverBinary(), './cmd/server'], { cwd: repoRoot, timeout: 300_000 });

  const env = appEnv();
  const persistedEnv = Object.fromEntries(
    ['ENV', 'PORT', 'BIND_ADDRESS', 'WORKER_HEALTH_PORT', 'DATABASE_URL', 'JWT_SECRET', 'APP_ENCRYPTION_KEY', 'APP_URL', 'PLUGIN_DIR', 'AUDIT_SPOOL_DIR'].map((key) => [key, env[key]]),
  );
  writeFileSync(statePath, JSON.stringify({ env: persistedEnv }, null, 2));

  await serverCommand('migrate');
  const server = spawn(serverBinary(), [], { cwd: workDir, env, stdio: ['ignore', 'ignore', 'inherit'] });
  const serverExit = new Promise((_, reject) => {
    server.once('exit', (code) => reject(new Error(`API exited with code ${code}`)));
  });
  serverExit.catch(() => undefined);
  await Promise.race([
    serverExit,
    waitFor('the API', async () => (await fetch(`${urls.api}/readyz`)).ok),
  ]);

  const require = createRequire(path.join(webDir, 'package.json'));
  const vitePath = require.resolve('vite');
  const vite = await import(new URL(`file:///${vitePath.replace(/\\/g, '/')}`).href);
  const devServer = await vite.createServer({
    root: webDir,
    configFile: path.join(webDir, 'vite.config.ts'),
    logLevel: 'warn',
    server: {
      port: ports.web,
      strictPort: true,
      proxy: { '/api': { target: urls.api, changeOrigin: true } },
    },
  });
  await devServer.listen();
  console.log(`Demo environment ready: ${urls.web}`);

  return async () => {
    await devServer.close();
    server.removeAllListeners('exit');
    server.kill();
    await removeContainers();
    console.log('Demo environment removed.');
  };
}

export async function down() {
  await removeContainers();
  console.log('Demo containers removed.');
}

export function readState() {
  return existsSync(statePath) ? JSON.parse(readFileSync(statePath, 'utf8')) : {};
}

export function writeState(patch) {
  writeFileSync(statePath, JSON.stringify({ ...readState(), ...patch }, null, 2));
}
