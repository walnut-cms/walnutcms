// Records short films of the real dashboard for the marketing site, in both
// themes. Each film is an H.264 file plus a WebP poster in www/public/films, with
// its chapter times in www/src/films.json.
// Needs ffmpeg on PATH. Pass film names to record only those.
import { execFile } from 'node:child_process';
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import path from 'node:path';
import { promisify } from 'node:util';
import { launchBrowser } from './browser.mjs';
import { chooseSite, signIn } from './capture.mjs';
import { releaseNoteType, sites } from './demo-content.mjs';
import { psql, readState, repoRoot, urls, workDir } from './env.mjs';

const run = promisify(execFile);
const outDir = path.join(repoRoot, 'www/public/films');
const timingFile = path.join(repoRoot, 'www/src/films.json');
const viewport = { width: 1280, height: 800 };
const deviceScaleFactor = 1.5;
const themes = ['light', 'dark'];

// Headless pages have no visible pointer, so draw one that follows the mouse.
function drawPointer() {
  const add = () => {
    if (document.getElementById('film-pointer')) return;
    const pointer = document.createElement('div');
    pointer.id = 'film-pointer';
    pointer.style.cssText = 'position:fixed;left:0;top:0;z-index:2147483647;pointer-events:none;will-change:transform;transform:translate(-99px,-99px)';
    pointer.innerHTML = '<svg width="26" height="26" viewBox="0 0 24 24" style="display:block;transition:scale .12s;transform-origin:20% 15%;filter:drop-shadow(0 1px 2px #0006)"><path d="M5 3l14 8.2-6.1 1.5L9.6 18z" fill="#111" stroke="#fff" stroke-width="1.6" stroke-linejoin="round"/></svg>';
    document.documentElement.append(pointer);
    const move = (event) => { pointer.style.transform = `translate(${event.clientX - 5}px, ${event.clientY - 3}px)`; };
    window.addEventListener('pointermove', move, true);
    window.addEventListener('pointerdown', () => { pointer.firstChild.style.scale = '.84'; }, true);
    window.addEventListener('pointerup', () => { pointer.firstChild.style.scale = '1'; }, true);
  };
  if (document.documentElement) add();
  document.addEventListener('DOMContentLoaded', add);
}

function director(page) {
  let at = { x: 760, y: 560 };
  const wait = (ms) => page.waitForTimeout(ms);
  const glide = async (x, y) => {
    const from = at;
    const frames = Math.round(Math.min(48, 16 + Math.hypot(x - from.x, y - from.y) / 16));
    for (let i = 1; i <= frames; i += 1) {
      const t = i / frames;
      const ease = t < 0.5 ? 4 * t ** 3 : 1 - (-2 * t + 2) ** 3 / 2;
      await page.mouse.move(from.x + (x - from.x) * ease, from.y + (y - from.y) * ease);
      await wait(12);
    }
    at = { x, y };
  };
  const point = async (locator, position = {}) => {
    await locator.waitFor();
    const hidden = await locator.evaluate((element) => {
      const { top, bottom } = element.getBoundingClientRect();
      if (top >= 0 && bottom <= innerHeight - 24) return false;
      element.scrollIntoView({ behavior: 'smooth', block: 'center' });
      return true;
    });
    if (hidden) await wait(700);
    const box = await locator.boundingBox();
    if (!box) throw new Error(`Not visible: ${locator}`);
    await glide(box.x + (position.x ?? box.width / 2), box.y + (position.y ?? box.height / 2));
  };
  const click = async (locator, position) => {
    await point(locator, position);
    await wait(140);
    await page.mouse.down();
    await wait(80);
    await page.mouse.up();
  };
  const type = async (text) => {
    for (const letter of text) {
      await page.keyboard.type(letter);
      await wait(letter === ' ' ? 62 : 34);
    }
  };
  const chapters = {};
  const cuts = [];
  const chapter = (name) => { chapters[name] = Date.now() / 1000; };
  const cut = async (action) => {
    const from = Date.now() / 1000;
    await action();
    cuts.push({ from, to: Date.now() / 1000 });
  };
  return { page, wait, glide, click, type, chapter, cut, chapters, cuts, start: () => page.mouse.move(at.x, at.y) };
}

// `chapter` marks a moment the site can jump to, and `cut` drops waiting time.
const films = (seeded) => ({
  sites: {
    path: '/content/article',
    play: async ({ page, wait, click, chapter }) => {
      const side = page.locator('aside');
      chapter('first');
      await wait(700);
      await click(side.getByRole('combobox'));
      await wait(550);
      await click(page.getByRole('option', { name: sites[1].name, exact: true }));
      chapter('second');
      await wait(2000);
      await click(side.getByRole('link', { name: releaseNoteType.name }));
      await wait(1800);
      await click(side.getByRole('link', { name: 'Article' }));
      await wait(1000);
      await click(side.getByRole('combobox'));
      await wait(550);
      await click(page.getByRole('option', { name: sites[0].name, exact: true }));
      chapter('back');
      await wait(1700);
    },
  },
  publish: {
    path: `/content/article/${seeded.entryIds?.water}`,
    entry: seeded.entryIds?.water,
    play: async ({ page, wait, click, type, cut, glide, chapter }) => {
      const toastGone = () => cut(async () => {
        await page.locator('[data-sonner-toast]').first().waitFor({ state: 'detached', timeout: 15_000 });
      });
      const paragraph = page.locator('.ProseMirror p').first();
      chapter('write');
      await wait(500);
      await click(paragraph, { x: 40, y: (await paragraph.boundingBox()).height - 12 });
      await page.keyboard.press('End');
      await wait(200);
      await type(' Plan for the dry version of the map.');
      await wait(450);
      await click(page.getByRole('button', { name: 'Save draft' }));
      await wait(500);
      await glide(1010, 240);
      await wait(300);
      await toastGone();
      chapter('publish');
      await click(page.getByRole('button', { name: 'Publish', exact: true }).first());
      await wait(700);
      await glide(1080, 230);
      await wait(1500);
      await toastGone();
      chapter('revise');
      await click(page.getByRole('button', { name: 'Start revision' }));
      await wait(700);
      await glide(1080, 230);
      await wait(1300);
      await toastGone();
      chapter('compare');
      await click(page.getByRole('button', { name: 'Show version history' }));
      await wait(500);
      await click(page.getByRole('tab', { name: /compare/i }));
      await wait(500);
      await click(page.getByText('Base version').locator('..').getByRole('combobox'));
      await wait(400);
      await click(page.getByRole('option', { name: 'Version 1', exact: true }));
      await wait(400);
      await click(page.getByRole('button', { name: 'View diff' }));
      await wait(3200);
    },
  },
});

// Undo what a film did to an entry, so the next theme starts from the same draft.
async function keepEntry(id) {
  const row = await psql(`SELECT row_to_json(e) FROM content_entries e WHERE id = '${id}'`);
  const columns = 'current_stage_key, draft_version_id, published_version_id, published_slug, published_at, version_sequence, updated_at';
  return () => psql(`
    UPDATE content_entries SET (${columns}) = (
      SELECT ${columns} FROM json_populate_record(NULL::content_entries, $film$${row}$film$)
    ) WHERE id = '${id}';
    DELETE FROM content_versions WHERE content_entry_id = '${id}' AND version_number > ${JSON.parse(row).version_sequence};
  `);
}

async function record(context, page, action) {
  const frames = [];
  const session = await context.newCDPSession(page);
  session.on('Page.screencastFrame', (frame) => {
    frames.push({ time: frame.metadata.timestamp, data: frame.data });
    session.send('Page.screencastFrameAck', { sessionId: frame.sessionId }).catch(() => undefined);
  });
  await session.send('Page.startScreencast', { format: 'jpeg', quality: 96 });
  await action();
  const ended = Date.now() / 1000;
  await session.send('Page.stopScreencast');
  await session.detach();
  return { frames, ended };
}

async function encode(name, { frames: recorded, ended: stopped }, { chapters, cuts }) {
  const shown = (time) => time - cuts.reduce((sum, { from, to }) => sum + Math.max(0, Math.min(time, to) - from), 0);
  const frames = recorded.map((frame) => ({ ...frame, time: shown(frame.time) }));
  const ended = shown(stopped);
  const dir = path.join(workDir, 'films', name);
  rmSync(dir, { recursive: true, force: true });
  mkdirSync(dir, { recursive: true });
  // Frames arrive only when something changes, so hold each one until the next.
  const list = frames.map((frame, i) => {
    writeFileSync(path.join(dir, `${i}.jpg`), Buffer.from(frame.data, 'base64'));
    const next = frames[i + 1]?.time ?? Math.max(ended, frame.time + 0.04);
    return `file '${i}.jpg'\nduration ${Math.max(0.001, next - frame.time).toFixed(4)}`;
  });
  list.push(`file '${frames.length - 1}.jpg'`);
  writeFileSync(path.join(dir, 'frames.txt'), list.join('\n'));
  const file = path.join(outDir, `${name}.mp4`);
  await run('ffmpeg', [
    '-v', 'error', '-y', '-f', 'concat', '-safe', '0', '-i', path.join(dir, 'frames.txt'),
    // Go through RGB: a direct range conversion rounds white to a pale green.
    '-vf', 'fps=30,format=gbrp,scale=out_range=tv:out_color_matrix=bt709,format=yuv420p',
    '-c:v', 'libx264', '-preset', 'slow', '-crf', '20', '-tune', 'animation',
    '-colorspace', 'bt709', '-color_primaries', 'bt709', '-color_trc', 'bt709',
    '-movflags', '+faststart', '-an', file,
  ]);
  await run('ffmpeg', ['-v', 'error', '-y', '-i', path.join(dir, '0.jpg'), '-quality', '88', path.join(outDir, `${name}.webp`)]);
  rmSync(dir, { recursive: true, force: true });
  const start = frames[0].time;
  return {
    duration: Number((ended - start).toFixed(2)),
    chapters: Object.fromEntries(Object.entries(chapters)
      .map(([key, time]) => [key, Number(Math.max(0, shown(time) - start).toFixed(2))])),
  };
}

function saveTiming(name, theme, timing) {
  const timings = existsSync(timingFile) ? JSON.parse(readFileSync(timingFile, 'utf8')) : {};
  timings[name] = { ...timings[name], [theme]: timing };
  writeFileSync(timingFile, `${JSON.stringify(timings, null, 2)}\n`);
}

export async function film(names = []) {
  mkdirSync(outDir, { recursive: true });
  const all = films(readState().seeded ?? {});
  const selected = Object.entries(all).filter(([name]) => !names.length || names.includes(name));
  const browser = await launchBrowser([`--force-device-scale-factor=${deviceScaleFactor}`]);
  const failures = [];
  for (const theme of themes) {
    const context = await browser.newContext({ viewport, deviceScaleFactor });
    await context.addInitScript(drawPointer);
    const page = await context.newPage();
    await signIn(page);
    await chooseSite(page);
    await page.evaluate((value) => localStorage.setItem('cms_theme', value), theme);
    for (const [name, { path: route, entry, play }] of selected) {
      const restore = entry && await keepEntry(entry);
      try {
        await page.goto(`${urls.web}${route}`);
        await page.waitForLoadState('networkidle').catch(() => undefined);
        await page.waitForTimeout(500);
        const actor = director(page);
        await actor.start();
        await page.waitForTimeout(200);
        const result = await record(context, page, () => play(actor));
        saveTiming(name, theme, await encode(`${name}-${theme}`, result, actor));
        console.log(`filmed ${name}-${theme} (${result.frames.length} frames)`);
      } catch (error) {
        failures.push(`${name} (${theme}): ${error.message.split('\n')[0]}`);
        await page.screenshot({ path: path.join(workDir, `failed-${name}-${theme}.png`) }).catch(() => undefined);
      } finally {
        await restore?.();
      }
    }
    await context.close();
  }
  await browser.close();
  if (failures.length) throw new Error(`Film failures:\n${failures.join('\n')}`);
}
