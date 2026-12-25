// Playwright is a dashboard dev dependency. Load it from web/ so the docs app
// does not need a second copy, and tolerate a browser build that is newer than
// the installed package expects.
import { existsSync, readdirSync } from 'node:fs';
import { createRequire } from 'node:module';
import { homedir } from 'node:os';
import path from 'node:path';
import { webDir } from './env.mjs';

const { chromium } = createRequire(path.join(webDir, 'package.json'))('@playwright/test');

function installedChromium() {
  const root = process.env.PLAYWRIGHT_BROWSERS_PATH || path.join(homedir(), 'AppData/Local/ms-playwright');
  if (!existsSync(root)) return undefined;
  const builds = readdirSync(root)
    .filter((name) => /^chromium-\d+$/.test(name))
    .sort((a, b) => Number(b.split('-')[1]) - Number(a.split('-')[1]));
  for (const build of builds) {
    const candidate = path.join(root, build, 'chrome-win64', 'chrome.exe');
    if (existsSync(candidate)) return candidate;
  }
  return undefined;
}

export async function launchBrowser(args = []) {
  try {
    return await chromium.launch({ args });
  } catch (error) {
    const executablePath = installedChromium();
    if (!executablePath) throw error;
    return chromium.launch({ executablePath, args });
  }
}
