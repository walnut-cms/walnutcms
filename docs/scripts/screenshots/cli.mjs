// Usage, from docs/:
//   node scripts/screenshots/cli.mjs all               Create the demo, capture everything, remove it
//   node scripts/screenshots/cli.mjs up                Keep a seeded demo running until stopped
//   node scripts/screenshots/cli.mjs capture [names]   Capture against a running demo
//   node scripts/screenshots/cli.mjs film [names]      Record the marketing site's films; add --running to use a running demo
//   node scripts/screenshots/cli.mjs down              Remove leftover demo containers
import { capture } from './capture.mjs';
import { down, up } from './env.mjs';
import { film } from './film.mjs';
import { seed } from './seed.mjs';

const args = process.argv.slice(2);
// Backups need restic on PATH, and only the settings-backups screen shows them.
const backups = !args.includes('--no-backups');
const [command = 'all', ...names] = args.filter((arg) => arg !== '--no-backups');

async function main() {
  if (command === 'capture') {
    await capture(names);
    return;
  }
  if (command === 'film' && names.includes('--running')) {
    await film(names.filter((name) => name !== '--running'));
    return;
  }
  if (command === 'down') {
    await down();
    return;
  }
  if (!['all', 'up', 'film'].includes(command)) {
    throw new Error(`Unknown command: ${command}`);
  }

  const stop = await up();
  const shutdown = async (code) => {
    await stop().catch((error) => console.error(error));
    process.exit(code);
  };
  process.on('SIGINT', () => shutdown(130));
  process.on('SIGTERM', () => shutdown(143));

  try {
    if (command === 'film') {
      await seed({ backups: false });
      await film(names);
      await shutdown(0);
    }
    await capture(['setup']);
    await seed({ backups });
    if (command === 'all') {
      await capture(names);
      await shutdown(0);
    }
    console.log('Press Ctrl+C to remove the demo environment.');
  } catch (error) {
    console.error(error);
    await shutdown(1);
  }
}

main().catch((error) => {
  console.error(error);
  process.exit(1);
});
