// Drives the real app UI in headless Chromium and writes screenshots; used by capture-app.sh only.
//   node tools/art/capture-app.mjs DEBUG_PORT LINK_FILE OUT_DIR GAME_ADDR PLAY_ADDR STATUS_URL WATCH_ADDR WATCH_STATUS_URL
// GAME_ADDR is the address the app's own owned server will listen on (Host screen); PLAY_ADDR and STATUS_URL are a
// loopback server that already holds a room and a score (Play screen); WATCH_ADDR and WATCH_STATUS_URL are a second one,
// run with -public-rooms, that is saved and watched (Saved servers shot). All data is synthetic.
//
// So that two runs give the same bytes, pin.mjs freezes the page clock and replaces the measured values and the random
// account ID in the app's answers with fixed example values (see there).
import {mkdir, readFile, writeFile} from 'node:fs/promises';
import {resolve} from 'node:path';
import {connect} from '../site_browser_cdp.mjs';
import {pinPage} from './pin.mjs';

const [port, linkFile, outDir, gameAddr, playAddr, statusUrl, watchAddr, watchStatusUrl] = process.argv.slice(2);
await mkdir(outDir, {recursive: true});
const c = await connect(Number(port));
const link = (await readFile(linkFile, 'utf8')).trim();
const click = selector => c.evaluate(`document.querySelector(${JSON.stringify(selector)}).click()`);
const fill = (selector, value) => c.evaluate(`{const x=document.querySelector(${JSON.stringify(selector)});x.value=${JSON.stringify(value)};x.dispatchEvent(new Event('input',{bubbles:true}));}`);
const idle = () => c.waitFor(`!document.querySelector('#refresh-state').disabled && document.querySelector('#error').hidden`);
const settle = async () => { await c.evaluate(`document.activeElement && document.activeElement.blur()`); await new Promise(r => setTimeout(r, 400)); };
const shot = async name => { await settle(); await c.evaluate(`window.scrollTo(0, 0)`); await c.screenshot(resolve(outDir, name + '.png')); console.log('wrote', name + '.png'); };
// One area of the page, from the top of the first element to the bottom of the last, full width of the content column.
const shotOf = async (name, first, last) => {
  await settle();
  const box = await c.evaluate(`(() => { const a = document.querySelector(${JSON.stringify(first)}).getBoundingClientRect(),
    b = document.querySelector(${JSON.stringify(last)}).getBoundingClientRect(), y = window.scrollY;
    return {x: Math.floor(Math.min(a.left, b.left)) - 16, y: Math.floor(a.top + y) - 16, width: Math.ceil(Math.max(a.right, b.right) - Math.min(a.left, b.left)) + 32, height: Math.ceil(b.bottom - a.top) + 32}; })()`);
  const r = await c.call('Page.captureScreenshot', {format: 'png', captureBeyondViewport: true, clip: {...box, scale: 1}});
  await writeFile(resolve(outDir, name + '.png'), Buffer.from(r.data, 'base64'));
  console.log('wrote', name + '.png');
};
const page = async name => { await click(`.navigation [data-page="${name}"]`); await c.waitFor(`!document.querySelector('#page-${name}').hidden`); await idle(); };

await pinPage(c, 1280, 1100);
await c.call('Page.enable'); await c.call('Page.navigate', {url: link});
await c.waitFor(`!!document.querySelector('#welcome') && !document.querySelector('#welcome').hidden`);
await idle();
await shot('app-welcome');

await click('[data-role="both"]');
await c.waitFor(`!document.querySelector('#setup').hidden`);
await click('#setup-skip');
await c.waitFor(`!document.querySelector('#workspace').hidden`);
await idle();

await page('host');
await fill('#host-bind', gameAddr);
await c.evaluate(`document.querySelector('#host-form').requestSubmit()`);
await c.waitFor(`document.querySelector('#host-badge').textContent === 'Running'`);
await idle();
await shot('app-host');

await page('play');
await fill('#play-server', playAddr);
await fill('#play-status-url', statusUrl);
await c.evaluate(`document.querySelector('#play-form').requestSubmit()`);
await c.waitFor(`document.querySelector('#play-badge').textContent === 'Reachable'`);
await idle();
await shot('app-play');

// Saved servers: the Play target and a watched server, each checked three times so the table shows its check history.
const save = async (name, addr, status, watch) => {
  await fill('#server-name', name); await fill('#server-address', addr); await fill('#server-status-url', status);
  await c.evaluate(`{const x=document.querySelector('#server-watch-rooms'); if (x.checked !== ${watch}) x.click();}`);
  await c.evaluate(`document.querySelector('#servers-form').requestSubmit()`);
  await c.waitFor(`[...document.querySelectorAll('#servers-body tr')].some(r => r.textContent.includes(${JSON.stringify(name)}))`);
  await idle();
};
await save('Alice test server', playAddr, statusUrl, false);
await save('Bob test server', watchAddr, watchStatusUrl, true);
for (let i = 0; i < 3; i++) {
  await click('#servers-check-all');
  await c.waitFor(`document.querySelector('#confirm-dialog').open`);
  await click('#confirm-accept');
  const done = i === 0 ? 'Reachable at the one check' : `of last ${i + 1}`;
  try { await c.waitFor(`[...document.querySelectorAll('#servers-body tr')].every(r => r.textContent.includes(${JSON.stringify(done)}))`); }
  catch (e) { console.error(await c.evaluate(`[...document.querySelectorAll('#servers-body tr')].map(r => r.textContent).join('\\n') + '\\nERR:' + document.querySelector('#error').textContent + '\\nNOTE:' + document.querySelector('#servers-error').textContent`)); throw e; }
  await idle();
}
await c.waitFor(`!document.querySelector('#watched-servers').hidden && !!document.querySelector('#watched-servers-list .watched-rooms li')`);
await idle();
await shotOf('app-servers', '#watched-servers', '#servers-panel');

await page('profile');
await fill('#profile-name', 'alice');
await c.evaluate(`document.querySelector('#profile-create-form').requestSubmit()`);
await c.waitFor(`!document.querySelector('#profile-details').hidden`);
await idle();
await shot('app-profile');

await page('home');
await shot('app-overview');
process.exit(0);
