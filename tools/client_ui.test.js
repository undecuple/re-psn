const {test} = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const ui = require('../app/internal/webui/assets/app.js');
const nonce = '1'.repeat(64), token = '2'.repeat(64);
const json = (value, status = 200) => new Response(JSON.stringify(value), {status, headers: {'Content-Type': 'application/json'}});
function storage(seed) {
  const data = new Map(seed ? [[ui.SESSION_KEY, seed]] : []), writes = [];
  return {data, writes, getItem: key => data.get(key), removeItem: key => data.delete(key), setItem: (key, value) => {writes.push(value); data.set(key, value);}};
}
test('private fragment is stripped before storage access and never becomes the stored API capability', async () => {
  let stripped = false;
  const store = storage(token), history = {replaceState: (_s, _t, target) => {assert.equal(target, '/'); stripped = true;}};
  const capture = ui.takeToken({hash: '#token=' + nonce, pathname: '/', search: '?ignored=1'}, history, () => {assert.equal(stripped, true); return store;});
  assert.deepEqual(capture, {bootstrap: nonce, token: ''});
  assert.equal(store.data.has(ui.SESSION_KEY), false);
  const calls = [];
  const result = await ui.openSession(capture, store, async (url, opts) => {calls.push(url); assert.equal(url, '/api/open'); assert.equal(opts.method, 'POST'); assert.equal(opts.headers.Authorization, 'Bearer ' + nonce); assert.equal(opts.body, '{}'); assert.equal(opts.credentials, 'omit'); assert.equal(opts.redirect, 'error'); return json({token});});
  assert.equal(result, token); assert.deepEqual(store.writes, [token]); assert.deepEqual(calls, ['/api/open']);
});
test('fresh invalid/spent bootstrap cannot fall back to an old session', async () => {
  const store = storage(token);
  assert.throws(() => ui.takeToken({hash: '#token=' + nonce + '&extra=1', pathname: '/'}, {replaceState() {}}, store), /private launch link/);
  assert.equal(store.data.has(ui.SESSION_KEY), false);
  const capture = ui.takeToken({hash: '#token=' + nonce, pathname: '/'}, {replaceState() {}}, store);
  await assert.rejects(ui.openSession(capture, store, async () => json({error: 'spent'}, 401)), /expired|already used/);
  assert.equal(store.data.has(ui.SESSION_KEY), false);
  await assert.rejects(ui.openSession(capture, store, async () => json({token: '<invalid>'})), /Invalid private session/);
});
test('fragment launch still works when browser storage is unavailable; reload requires a saved API key', async () => {
  let stripped = false;
  const capture = ui.takeToken({hash: '#token=' + nonce, pathname: '/local'}, {replaceState() {stripped = true;}}, () => {assert.equal(stripped, true); throw new Error('storage blocked');});
  assert.equal(await ui.openSession(capture, () => {throw new Error('blocked');}, async () => json({token})), token);
  assert.throws(() => ui.takeToken({hash: '', pathname: '/'}, {replaceState() {}}, null), /Relaunch/);
  const saved = ui.takeToken({hash: '', pathname: '/'}, {replaceState() {}}, storage(token));
  assert.equal(await ui.openSession(saved, null, () => {throw new Error('no exchange on refresh');}), token);
});
test('API requests stay on fixed local routes with header authorization and strict fetch policies', async () => {
  const calls = [], api = ui.makeAPI(token, async (url, options) => {calls.push([url, options]); return json({settings: {mode: 'play'}});});
  await api.state(); await api.post('/api/friends', {action: 'request', id: 'rp1-' + 'a'.repeat(64)});
  assert.equal(calls[0][0], '/api/state'); assert.equal(calls[0][1].method, 'GET');
  const [url, options] = calls[1]; assert.equal(url, '/api/friends'); assert.equal(options.method, 'POST'); assert.equal(options.headers.Authorization, 'Bearer ' + token); assert.equal(options.headers['Content-Type'], 'application/json'); assert.equal(options.cache, 'no-store'); assert.equal(options.credentials, 'omit'); assert.equal(options.redirect, 'error'); assert.equal(options.referrerPolicy, 'no-referrer'); assert.equal(JSON.parse(options.body).action, 'request');
  for (const foreign of ['https://example.invalid/api/state', '//example.invalid', '/api/open', '/api/state?token=' + token, '/api/exec']) await assert.rejects(api.post(foreign), /Unsupported/);
  await assert.rejects(api.post('/api/state'), /Unsupported/); assert.equal(calls.length, 2);
});
test('saved-server routes are fixed local POSTs and nothing else under that prefix is reachable', async () => {
  const calls = [], api = ui.makeAPI(token, async (url, options) => {calls.push([url, options]); return json({settings: {mode: 'play'}});});
  for (const route of ['add', 'remove', 'check', 'check-all', 'use', 'export', 'preview', 'import', 'clear-history']) await api.post('/api/servers/' + route, {server: 'h:1'});
  assert.deepEqual(calls.map(c => c[0]), ['add', 'remove', 'check', 'check-all', 'use', 'export', 'preview', 'import', 'clear-history'].map(r => '/api/servers/' + r));
  assert.ok(calls.every(c => c[1].method === 'POST' && c[1].redirect === 'error' && c[1].credentials === 'omit' && c[1].headers.Authorization === 'Bearer ' + token));
  for (const other of ['/api/servers', '/api/servers/', '/api/servers/import/', '/api/servers/../settings', '/api/servers/add?x=1', '/api/servers/history', '/api/servers/clear-history/']) await assert.rejects(api.post(other, {}), /Unsupported/);
  assert.equal(calls.length, 9);
});
test('the saved-server form sends the room watching choice and the original address pair for an edit', () => {
  const fields = {name: ' Friends ', server: ' play.example.org:36100 ', statusURL: ' https://play.example.org/status ', watching: false};
  const added = {name: 'Friends', server: 'play.example.org:36100', status_url: 'https://play.example.org/status', partner: false};
  assert.deepEqual(ui.serverFormBody(fields, null), added);
  const original = {server: 'play.example.org:36100', status_url: 'https://play.example.org/old-status'};
  assert.deepEqual(ui.serverFormBody({...fields, watching: true}, original), {...added, partner: true, replace: original});
  assert.deepEqual(ui.serverFormBody(fields, original), {...added, replace: original});
});
test('page text names room watching as the one thing contacted without a button press', () => {
  const html = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/index.html'), 'utf8');
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  const exception = 'you chose to show rooms for, which the app asks about every 30 seconds or so while this window is open';
  assert.equal(html.split(exception).length - 1, 3);
  for (const old of ['Nothing here is contacted until you press Check', 'Nothing in it is contacted until you press Check', 'Nothing is contacted until you press a button. These']) assert.equal(html.includes(old), false, old);
  assert.equal(js.includes('Nothing is contacted until you do'), false);
});
test('the saved-server checkbox starts unchecked and Edit restores the saved choice', () => {
  const html = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/index.html'), 'utf8');
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  assert.match(html, /<form id="servers-form">[\s\S]*?<input id="server-watch-rooms" type="checkbox" autocomplete="off">Show this server's rooms<\/label>/);
  assert.match(js, /serverButton\('Edit', e, editServer\)/);
  assert.match(js, /\$\('server-watch-rooms'\)\.checked = e\.partner === true/);
  assert.match(js, /watching: \$\('server-watch-rooms'\)\.checked/);
  assert.match(js, /if \(e\.partner\).*'Watching rooms'/);
});
test('game routes are fixed local POSTs and nothing else under that prefix is reachable', async () => {
  const calls = [], api = ui.makeAPI(token, async (url, options) => {calls.push([url, options]); return json({settings: {mode: 'play'}});});
  for (const route of ['add', 'remove', 'use', 'play']) await api.post('/api/games/' + route, {name: 'g'});
  assert.deepEqual(calls.map(c => c[0]), ['add', 'remove', 'use', 'play'].map(r => '/api/games/' + r));
  assert.ok(calls.every(c => c[1].method === 'POST' && c[1].redirect === 'error' && c[1].credentials === 'omit' && c[1].headers.Authorization === 'Bearer ' + token));
  for (const other of ['/api/games', '/api/games/', '/api/games/use/', '/api/games/../settings', '/api/games/add?x=1', '/api/games/export', '/api/games/play/', '/api/games/start']) await assert.rejects(api.post(other, {}), /Unsupported/);
  assert.equal(calls.length, 4);
});
test('the line for a game holds only a plain address and name, and is empty otherwise', () => {
  assert.equal(ui.gameLine('play.example.org:36100', 'Gamer_9'), 'PS3_NET_ONLINE=1 PSNR_SERVER=play.example.org:36100 PS3_NP_ONLINE_ID=Gamer_9');
  assert.equal(ui.gameLine('[::1]:36100', ''), 'PS3_NET_ONLINE=1 PSNR_SERVER=[::1]:36100');
  for (const bad of ['a;touch x:1', '$(cmd):1', 'a b:1', 'a`id`:1', "a'b:1", 'a"b:1', 'a|b:1', 'a&b:1', 'a\nb:1', '', undefined, 5]) assert.equal(ui.gameLine(bad, ''), '', String(bad));
  for (const bad of ['ab', 'has space', 'a;b;c', '$(x)abc', 'x'.repeat(17)]) assert.equal(ui.gameLine('h:1', bad), '', bad);
});
test('the games panel has the ids the script uses, sits after the saved servers, and runs nothing', () => {
  const html = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/index.html'), 'utf8'), js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  for (const id of ['games-panel', 'games-title', 'games-count', 'games-error', 'games-form', 'game-name', 'game-server', 'game-player', 'game-title-id', 'game-program', 'game-args', 'game-args-add', 'game-args-none', 'game-save', 'game-edit-cancel', 'play-join-start', 'play-join-game', 'play-join-play', 'play-join-starts', 'games-line-box', 'games-line', 'games-line-copy', 'games-line-note', 'games-body']) assert.match(html, new RegExp('id="' + id + '"'));
  assert.ok(html.indexOf('id="servers-panel"') < html.indexOf('id="games-panel"'));
  assert.match(html, /<input id="games-line" readonly>/); assert.match(js, /renderGames\(\); renderGameServers\(\);/);
  // The page never spawns, fetches or opens anything for a game: Play only asks the app, through its fixed local route.
  const games = js.slice(js.indexOf('// Games: a name'), js.indexOf('async function checkServer'));
  assert.doesNotMatch(games, /window\.open|location\.|fetch\(|spawn|exec/);
});
test('API errors are bounded text, redact capabilities and distinguish an expired session', async () => {
  const api = ui.makeAPI(token, async () => json({error: '<script>bad</script> ' + token}, 400));
  await assert.rejects(api.post('/api/settings', {}), error => error.message === '<script>bad</script> [redacted]');
  await assert.rejects(ui.makeAPI(token, async () => json({}, 401)).state(), error => error.status === 401 && /session expired/.test(error.message));
  await assert.rejects(ui.makeAPI(token, async () => new Response('{malformed')).state(), SyntaxError);
  await assert.rejects(ui.makeAPI(token, async () => new Response(new Uint8Array([0xff]))).state(), TypeError);
});
test('the window key comes only from the window object, rides on every request and is redacted from errors', async () => {
  const key = 'a3'.repeat(32);
  assert.equal(ui.windowKeyOf({__rePsnWindowKey: key}), key);
  for (const bad of [{}, {__rePsnWindowKey: key.toUpperCase()}, {__rePsnWindowKey: key.slice(1)}, {__rePsnWindowKey: key + '3'}, {__rePsnWindowKey: 42}, {__rePsnWindowKey: [key]}]) assert.equal(ui.windowKeyOf(bad), '');
  assert.equal(ui.windowKeyOf(null), ''); assert.equal(ui.windowKeyOf(undefined), '');
  assert.equal(ui.windowKeyOf({get __rePsnWindowKey() { throw new Error('blocked'); }}), '');
  const calls = [], api = ui.makeAPI(token, async (url, options) => {calls.push([url, options]); return json({settings: {mode: 'play'}});}, key);
  await api.state(); await api.post('/api/games/play', {name: 'G'}); await api.export('synthetic passphrase').catch(() => {});
  assert.equal(calls.length, 3);
  for (const [, options] of calls) { assert.equal(options.headers[ui.WINDOW_HEADER], key); assert.equal(options.headers.Authorization, 'Bearer ' + token); assert.equal(options.credentials, 'omit'); }
  assert.ok(calls.every(([url, options]) => !url.includes(key) && !String(options.body || '').includes(key)), 'the key never goes in a path or a body');
  const plain = [], browser = ui.makeAPI(token, async (url, options) => {plain.push(options); return json({settings: {mode: 'play'}});});
  await browser.state(); await browser.post('/api/settings', {});
  assert.ok(plain.every(options => !(ui.WINDOW_HEADER in options.headers)), 'a page without a key sends no window header');
  await assert.rejects(ui.makeAPI(token, async () => json({error: 'refused ' + key + ' ' + token}, 403), key).post('/api/settings', {}), error => error.status === 403 && error.message === 'refused [redacted] [redacted]');
  await assert.rejects(ui.makeAPI(token, async () => json({error: 'refused here'}, 403)).post('/api/settings', {}), error => error.message === 'refused here');
});
test('a browser tab onto an app the window started says it can only look, and the key is never stored', () => {
  const key = '3'.repeat(64);
  assert.equal(ui.windowOnlyNote({window_only: true}, ''), ui.WINDOW_ONLY_NOTE);
  assert.match(ui.WINDOW_ONLY_NOTE, /re-psn-app ui --browser/);
  assert.equal(ui.windowOnlyNote({window_only: true}, key), '');
  assert.equal(ui.windowOnlyNote({window_only: false}, ''), '');
  assert.equal(ui.windowOnlyNote({}, ''), ''); assert.equal(ui.windowOnlyNote(null, ''), '');
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  assert.doesNotMatch(js, /setItem\([^)]*[wW]indowKey/);
  assert.match(js, /const windowKey = windowKeyOf\(window\); api = makeAPI\(token, fetch\.bind\(window\), windowKey\);/);
  const session = js.slice(js.indexOf('function takeToken'), js.indexOf('function catalogBody'));
  assert.doesNotMatch(session, /windowKey|__rePsnWindowKey/, 'the launch exchange and session storage never see the key');
});
test('catalog preview does not erase duplicate/case-alias/unknown input from backend validation', () => {
  const raw = '{"title_id":"ONE","title_id":"TWO","Title_ID":"ALIAS","unknown":true}';
  const posted = JSON.parse(JSON.stringify(ui.catalogBody(raw)));
  assert.equal(posted.catalog, raw); assert.equal(typeof posted.catalog, 'string');
  assert.throws(() => ui.catalogBody('{malformed'), SyntaxError);
  assert.throws(() => ui.catalogBody('[]'), /JSON object/);
  assert.throws(() => ui.catalogBody(' '.repeat(4 * 1024 * 1024 + 1)), /4 MiB/);
});
test('backup transport accepts ciphertext only and enforces streaming/decoded size limits', async () => {
  const archive = new Uint8Array(64); archive.set(new TextEncoder().encode('RPSNBAK1'));
  const api = ui.makeAPI(token, async () => new Response(archive, {headers: {'Content-Type': 'application/octet-stream'}}));
  assert.deepEqual(await api.export('synthetic passphrase'), archive);
  await assert.rejects(ui.makeAPI(token, async () => json({seed: 'unexpected'})).export('synthetic passphrase'), /encrypted backup/);
  await assert.rejects(ui.makeAPI(token, async () => new Response(new Uint8Array(64), {headers: {'Content-Type': 'application/octet-stream'}})).export('synthetic passphrase'), /supported encrypted/);
  const chunks = new ReadableStream({start(controller) {controller.enqueue(new Uint8Array(8)); controller.enqueue(new Uint8Array(9)); controller.close();}});
  await assert.rejects(ui.responseBytes(new Response(chunks), 16), /size limit/);
  await assert.rejects(ui.responseBytes(new Response('small', {headers: {'Content-Length': '99'}}), 16), /size limit/);
  assert.throws(() => ui.base64(new Uint8Array(ui.MAX_ARCHIVE + 1)), /size limit/);
  const bytes = new Uint8Array([0, 1, 127, 128, 255]); assert.deepEqual([...Buffer.from(ui.base64(bytes), 'base64')], [...bytes]);
});
test('role and target policies keep player and operator contexts separate', () => {
  for (const role of ['', 'play', 'host', 'both']) {assert.equal(ui.personal(role), ['play', 'both'].includes(role)); assert.equal(ui.hosting(role), ['host', 'both'].includes(role));}
  assert.equal(ui.clientAddress('0.0.0.0:36100'), '127.0.0.1:36100'); assert.equal(ui.clientAddress('[::]:36100'), '[::1]:36100'); assert.equal(ui.clientAddress('192.0.2.2:36100'), '192.0.2.2:36100');
  assert.equal(ui.localBind('127.0.0.1:36100'), true); assert.equal(ui.localBind('[::1]:36100'), true); assert.equal(ui.localBind('0.0.0.0:36100'), false);
  const state = {settings: {social_origin: 'https://one.example.invalid/'}, profile: {relays: [{origin: 'https://two.example.invalid', state: {friends: ['other']}}, {origin: 'https://one.example.invalid', state: {friends: ['selected']}}]}};
  assert.deepEqual(ui.selectedRelay(state).state.friends, ['selected']); state.settings.social_origin = 'https://unknown.example.invalid'; assert.equal(ui.selectedRelay(state), undefined);
});
test('ageWords gives plain elapsed time', () => {
  const now = 1_000_000_000;
  assert.equal(ui.ageWords(0, now), 'not checked');
  assert.equal(ui.ageWords(now - 12000, now), '12 s ago');
  assert.equal(ui.ageWords(now + 5000, now), '0 s ago');
  assert.equal(ui.ageWords(now - 59000, now), '59 s ago');
  assert.equal(ui.ageWords(now - 180000, now), '3 min ago');
  assert.equal(ui.ageWords(now - 3600000, now), 'over an hour ago');
});
test('historyLine says how a saved server did over its kept checks, or a dash', () => {
  assert.equal(ui.historyLine(undefined), '—');
  assert.equal(ui.historyLine({checks: 0, reachable: 0, best_ms: 0, worst_ms: 0, last_at: 0, last: []}), '—');
  assert.equal(ui.historyLine({checks: 10, reachable: 9, best_ms: 18, worst_ms: 240}), 'Reachable 9 of last 10 · best 18 ms, worst 240 ms');
  assert.equal(ui.historyLine({checks: 3, reachable: 0, best_ms: 0, worst_ms: 0}), 'Reachable 0 of last 3');
  assert.equal(ui.historyLine({checks: 4, reachable: 1, best_ms: 33, worst_ms: 33}), 'Reachable 1 of last 4 · 33 ms');
  assert.equal(ui.historyLine({checks: 2, reachable: 2, best_ms: 7, worst_ms: 7}), 'Reachable 2 of last 2 · 7 ms');
  assert.equal(ui.historyLine({checks: 1, reachable: 1, best_ms: 12, worst_ms: 12}), 'Reachable at the one check so far · 12 ms');
  assert.equal(ui.historyLine({checks: 1, reachable: 0}), 'Not reachable at the one check so far');
  assert.equal(ui.historyLine({checks: 2, reachable: 5, best_ms: 1, worst_ms: 2}), 'Reachable 2 of last 2 · best 1 ms, worst 2 ms', 'reachable never exceeds checks');
  assert.equal(ui.historyLine({checks: 'x', reachable: 1}), '—');
});
test('historySpark draws one glyph per kept check by ping band and a cross for unreachable, with the same in words', () => {
  const h = {checks: 6, last: [[1, 18], [1, 99], [1, 100], [1, 249], [0, 0], [1, 250]]};
  assert.equal(ui.historySpark(h), '▂▂▅▅✕█');
  assert.equal(ui.historySparkLabel(h), 'Last 6 checks, oldest first: fast, fast, OK, OK, not reachable, slow');
  assert.equal(ui.historySpark({last: [[1, 0]]}), '▂', 'a sub-millisecond round trip is fast');
  assert.equal(ui.historySparkLabel({last: [[0, 0]]}), 'Last check: not reachable');
  assert.equal(ui.historySpark(undefined), ''); assert.equal(ui.historySparkLabel({last: []}), '');
  assert.equal(ui.historySpark({last: [[1, 5], 'junk', [1]]}), '▂', 'malformed rows are skipped');
  const many = {last: Array.from({length: 14}, (_, i) => [i % 2, i % 2 ? 300 : 0])};
  assert.equal([...ui.historySpark(many)].length, 10, 'never more than ten glyphs');
  assert.doesNotMatch(ui.historySparkLabel(h), /[▂▅█✕]/, 'the spoken form has no glyphs');
});
test('historyAge uses ageWords for the newest kept check only', () => {
  const now = 1_000_000_000;
  assert.equal(ui.historyAge({last_at: now - 180000}, now), 'Checked 3 min ago');
  assert.equal(ui.historyAge({last_at: 0}, now), '');
  assert.equal(ui.historyAge(undefined, now), '');
});
test('historyClearWords counts only servers with kept checks', () => {
  assert.deepEqual(ui.historyClearWords([]), {count: 0, text: 'There is no check history to clear.'});
  assert.equal(ui.historyClearWords([{history: {checks: 0}}, {}]).count, 0);
  const one = ui.historyClearWords([{history: {checks: 3}}, {history: {checks: 0}}]);
  assert.equal(one.count, 1); assert.match(one.text, /of 1 saved server on this computer\. Your saved servers and their latest result stay\./);
  assert.match(ui.historyClearWords([{history: {checks: 3}}, {history: {checks: 1}}]).text, /of 2 saved servers/);
});
test('Clear history is on the Saved servers page with an in-page step, and Home has none', () => {
  const html = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/index.html'), 'utf8'), js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  const panel = html.slice(html.indexOf('id="servers-panel"'), html.indexOf('id="games-panel"'));
  for (const id of ['servers-history-clear', 'servers-history-confirm', 'servers-history-go', 'servers-history-cancel']) assert.ok(panel.includes('id="' + id + '"'), id);
  assert.match(panel, /<th scope="col">Recent checks<\/th>/);
  assert.equal((html.match(/servers-history-clear/g) || []).length, 1, 'one Clear history button only');
  assert.doesNotMatch(js, /window\.confirm|[^.\w]confirm\(\s*['"]Clear/, 'clearing never uses a browser or dialog prompt');
});
test('setupSteps computes rows from state alone for each role', () => {
  const play = {settings: {mode: 'play', server: '', status_url: '', name: ''}, host: {running: false, address: ''}, play: {checked_at: 0}};
  assert.deepEqual(ui.setupSteps(play).map(s => [s.id, s.done]), [['server', false], ['name', false], ['check', false]]);
  play.settings.server = 'play.example.org:36100'; play.settings.name = 'player1'; play.play.checked_at = 5;
  assert.deepEqual(ui.setupSteps(play).map(s => s.done), [true, true, true]);
  assert.match(ui.setupSteps(play)[1].detail, /Not checked, not protected by a password/);
  const host = {settings: {mode: 'host', host_address: '127.0.0.1:36100'}, host: {running: false, address: ''}, play: {checked_at: 0}};
  let rows = ui.setupSteps(host);
  assert.deepEqual(rows.map(s => [s.id, s.done]), [['listen', true], ['running', false], ['share', false]]);
  assert.match(rows[0].detail, /Friends cannot reach it/);
  host.host = {running: true, address: '127.0.0.1:36100'}; assert.equal(ui.setupSteps(host)[2].done, false);
  host.host = {running: true, address: '192.0.2.2:36100'}; assert.equal(ui.setupSteps(host)[2].done, true);
  assert.equal(ui.setupSteps({...host, settings: {mode: 'both', host_address: '192.0.2.2:36100'}}).length, 6);
  assert.ok(ui.setupSteps(play).every(s => ['play', 'settings', 'host'].includes(s.page)));
});
test('the setup checklist makes no request before its button is pressed', async () => {
  const calls = [];
  const api = ui.makeAPI(token, async (url, options) => {calls.push(url); return json({settings: {mode: 'play'}});});
  const state = {settings: {mode: 'play', server: 'play.example.org:36100'}, host: {}, play: {}};
  ui.setupSteps(state); ui.ageWords(0, Date.now());
  assert.equal(calls.length, 0);
  await api.post('/api/settings', {...state.settings, setup_done: true});
  assert.deepEqual(calls, ['/api/settings']);
});
test('setup_done has no form control but the settings draft carries it', () => {
  const root = path.join(__dirname, '../app/internal/webui/assets'), html = fs.readFileSync(path.join(root, 'index.html'), 'utf8'), js = fs.readFileSync(path.join(root, 'app.js'), 'utf8');
  assert.doesNotMatch(js, /settingFields = \{[^}]*setup_done/); assert.match(js, /out\.setup_done = !!state\.settings\.setup_done/); assert.match(js, /mode: b\.dataset\.role, \.\.\.\(state\.settings\.mode \? \{\} : \{setup_done: false\}\)/);
  for (const id of ['setup', 'setup-list', 'setup-count', 'setup-skip', 'play-age', 'play-next', 'play-rooms-note', 'play-copy', 'play-copy-text', 'play-copy-btn', 'play-copy-note', 'play-hints', 'play-hints-list', 'play-saved', 'play-saved-pick', 'play-saved-select', 'play-saved-note', 'play-saved-empty', 'play-saved-manage', 'servers-title']) assert.match(html, new RegExp('id="' + id + '"'));
});
test('roomsNote says what an empty or partial room list means', () => {
  const ok = {status: 'reachable', rooms: [], unlisted: 0};
  assert.equal(ui.roomsNote({status: 'unchecked'}), '');
  assert.equal(ui.roomsNote({status: 'unavailable', source: 'game_connection'}), '');
  assert.match(ui.roomsNote({...ok, source: 'game_connection', titled: false}), /reached, but no rooms are listed because no title ID or status URL was set/);
  assert.match(ui.roomsNote({...ok, source: 'game_connection', titled: false, status_fallback: true}), /status URL could not be read.*no title ID or status URL/);
  assert.match(ui.roomsNote({...ok, source: 'game_connection', titled: true}), /lists no rooms for this title ID/);
  assert.equal(ui.roomsNote({...ok, source: 'game_connection', titled: true, rooms: [{id: '1'}]}), '');
  assert.match(ui.roomsNote({...ok, source: 'status_page'}), /status page lists no public rooms/);
  assert.match(ui.roomsNote({...ok, source: 'status_page', unlisted: 1}), /counts 1 unlisted room on this server, without names/);
  assert.match(ui.roomsNote({...ok, source: 'status_page', unlisted: 4, rooms: [{id: '1'}]}), /counts 4 unlisted rooms on this server/);
  assert.doesNotMatch(ui.roomsNote({...ok, source: 'game_connection', titled: true}), /unlisted/);
  assert.match(ui.roomsNote({...ok, source: 'status_page', titled: true}), /no public rooms for this title ID/);
  assert.match(ui.roomsNote({...ok, source: 'status_page', titled: true, unlisted: 3, rooms: [{id: '1'}]}), /3 unlisted rooms on this server, for any title/);
  assert.match(ui.roomsNote({...ok, source: 'game_connection', titled: true, status_fallback: true}), /status URL could not be read.*no rooms for this title ID/);
});
test('failureHints picks "may" hints by failure kind and never claims a cause', () => {
  assert.deepEqual(ui.failureHints({status: 'reachable'}), []);
  assert.deepEqual(ui.failureHints(null), []);
  const of = p => ui.failureHints({status: 'unavailable', ...p});
  assert.match(of({kind: 'refused'}).join(' '), /port may be wrong.*may not be running/);
  assert.doesNotMatch(of({kind: 'refused'}).join(' '), /firewall|token/);
  assert.match(of({kind: 'timeout'}).join(' '), /firewall or router may be blocking/);
  assert.match(of({kind: 'status'}).join(' '), /status URL may be mistyped/);
  assert.match(of({kind: 'status'}).join(' '), /may need an access token/);
  assert.match(of({kind: 'timeout', used_status_url: true}).join(' '), /may need an access token/);
  assert.deepEqual(of({kind: 'surprise'}), of({kind: 'other'}));
  assert.deepEqual(of({}), of({kind: 'other'}));
  for (const kind of ['refused', 'timeout', 'status', 'other', '']) for (const h of of({kind, used_status_url: true})) assert.match(h, /\bmay\b/, h);
});
test('copyText reports copied or manual and never throws', async () => {
  const written = [];
  assert.equal(await ui.copyText('play.example.org:36100', {writeText: async v => {written.push(v);}}), 'copied');
  assert.deepEqual(written, ['play.example.org:36100']);
  assert.equal(await ui.copyText('play.example.org:36100', {writeText: async () => {throw new Error('blocked');}}), 'manual');
  assert.equal(await ui.copyText('play.example.org:36100', {writeText: () => {throw new Error('blocked');}}), 'manual');
  assert.equal(await ui.copyText('play.example.org:36100', undefined), 'manual');
  assert.equal(await ui.copyText('play.example.org:36100', {}), 'manual');
  assert.equal(await ui.copyText('', {writeText: async () => {throw new Error('must not be called');}}), 'manual');
});
test('Copy address on saved servers: note words, markup id, and no dirty flag or request', () => {
  assert.equal(ui.copyAddressNote('copied', 'play.example.org:36100'), 'play.example.org:36100 copied.');
  assert.match(ui.copyAddressNote('manual', 'play.example.org:36100'), /selected: press Ctrl\+C/);
  const html = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/index.html'), 'utf8'), js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  assert.equal(ui.copyAddressLabel("Friends' server"), "Copy address of Friends' server");
  assert.match(html, /id="servers-copy-note" role="status" aria-live="polite" hidden>/);
  const body = js.slice(js.indexOf('function copyButton'), js.indexOf('function serverButton'));
  assert.doesNotMatch(body, /Dirty|api\.|fetch|mutates/);
  assert.match(js, /serversKey = key; copyNote\(''\)/);
  assert.match(js.slice(js.indexOf('async function removeServer'), js.indexOf('async function checkAllServers')), /copyNote\(''\)/);
});
test('the Play helpers and the copy decision make no request', async () => {
  const calls = [], real = globalThis.fetch;
  globalThis.fetch = async url => {calls.push(url); return json({});};
  try {
    ui.roomsNote({status: 'reachable', source: 'status_page', rooms: [], unlisted: 2}); ui.failureHints({status: 'unavailable', kind: 'timeout'});
    await ui.copyText('play.example.org:36100', {}); await ui.copyText('play.example.org:36100', {writeText: async () => {}});
  } finally {globalThis.fetch = real;}
  assert.deepEqual(calls, []);
});
test('a local GET begun before an action cannot overwrite that action with an old role', async () => {
  const guard = ui.readGuard(), renders = []; let release;
  const old = new Promise(resolve => {release = resolve;}), generation = guard.capture();
  const read = old.then(value => {if (guard.current(generation)) renders.push(value);});
  guard.invalidate(); renders.push('new host role'); release('old play role'); await read;
  assert.deepEqual(renders, ['new host role']);
  const fresh = guard.capture(); assert.equal(guard.current(fresh), true);
});
test('HTML uses local assets, labeled forms and distinct role cards without executable content injection', () => {
  const root = path.join(__dirname, '../app/internal/webui/assets'), html = fs.readFileSync(path.join(root, 'index.html'), 'utf8'), js = fs.readFileSync(path.join(root, 'app.js'), 'utf8');
  const ids = [...html.matchAll(/\bid="([^"]+)"/g)].map(x => x[1]); assert.equal(new Set(ids).size, ids.length);
  for (const id of ['play-form', 'host-form', 'profile-create-form', 'catalog-form', 'friend-request-form', 'export-form', 'restore-form', 'settings-form', 'confirm-dialog']) assert.ok(ids.includes(id), id);
  for (const role of ['play', 'host', 'both']) assert.match(html, new RegExp('class="role-card" data-role="' + role + '"'));
  assert.match(html, /script defer src="\/app.js"/); assert.match(html, /href="\/app.css"/); assert.doesNotMatch(html, /<script[^>]*>[^<]+|\son\w+=|style=|(?:src|href)="https?:/i);
  assert.doesNotMatch(js, /\.innerHTML|\.outerHTML|insertAdjacentHTML|\beval\(|new Function|localStorage/);
  for (const input of ['export-passphrase', 'export-confirm', 'restore-passphrase']) assert.match(html, new RegExp('id="' + input + '" type="password"'));
  assert.equal(ui.clean('\x1b[31mname\u202espoof'), '[31mnamespoof');
  // Line and paragraph separators and invisible characters, which the app refuses in a program path or argument, are dropped.
  for (const c of ['\u2028', '\u2029', '\u00ad', '\u034f', '\u180e', '\u200b', '\u200c', '\u200d', '\u2060', '\u2064', '\ufeff', '\ufe00', '\ufe0f', '\u{e0100}', '\u{e01ef}']) assert.equal(ui.clean('a' + c + 'b'), 'ab', 'U+' + c.codePointAt(0).toString(16));
  assert.equal(ui.clean('caf\u00e9 \u65e5\u672c \u2764 \u{1f3ae}'), 'caf\u00e9 \u65e5\u672c \u2764 \u{1f3ae}');
});
test('every static id that app.js looks up exists in index.html', () => {
  const root = path.join(__dirname, '../app/internal/webui/assets'), html = fs.readFileSync(path.join(root, 'index.html'), 'utf8'), js = fs.readFileSync(path.join(root, 'app.js'), 'utf8');
  const ids = new Set([...html.matchAll(/\bid="([^"]+)"/g)].map(x => x[1]));
  // Matches $('id'), text('id', ...), show('id', ...), submit('id', ...) and tableRows('id', ...): a quoted literal followed by , or ).
  // A literal followed by anything else, such as $('page-' + page), is built at run time and is covered by the allow-list below.
  const lookup = /(?:\$|\b(?:text|show|submit|tableRows))\(\s*'([a-z][a-z0-9-]*)'\s*[,)]/g;
  const used = new Set([...js.matchAll(lookup)].map(x => x[1]));
  assert.ok(used.size > 50, 'the scan found only ' + used.size + ' ids; the pattern no longer matches the helpers');
  assert.deepEqual([...used].filter(id => !ids.has(id)), [], 'ids read by app.js but missing from index.html');
  // Ids app.js reads through a variable, so the scan above cannot see them. Each is listed with where it is built.
  const dynamic = [
    ...[...js.matchAll(/'(setting-[a-z-]+)'/g)].map(x => x[1]), // settingFields values, read with $(id) in fillSettings
    ...[...html.matchAll(/data-page="([a-z]+)"/g)].map(x => 'page-' + x[1]) // navigate() reads $('page-' + page)
  ];
  assert.ok(dynamic.length > 8);
  assert.deepEqual(dynamic.filter(id => !ids.has(id)), [], 'dynamically read ids missing from index.html');
  assert.match(js, /\$\('page-' \+ page\)/); assert.match(js, /const settingFields = \{/);
});
// The picker lives after app.js's browser-only early return, so these tests cut its source out and run it against a small fake DOM.
// Each cut is asserted to exist, so a rename fails loudly instead of leaving a test that checks nothing.
function pickerHarness(list, fields = {}) {
  const src = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  const start = src.indexOf('let pickerKey'), end = src.indexOf('async function checkServer');
  assert.ok(start > 0 && end > start, 'picker block not found');
  const change = src.match(/\$\('play-saved-select'\)\.addEventListener\('change', async \(\) => \{[\s\S]*?\n  \}\);/), input = src.match(/\$\('play-form'\)\.addEventListener\('input', event => \{[^\n]*\}\);/), manage = src.match(/\$\('play-saved-manage'\)\.addEventListener\('click', [^\n]*\);/);
  assert.ok(change && input && manage, 'picker listeners not found');
  const els = {}, handlers = {};
  const select = () => { let value = '', options = []; return {get value() {return value;}, set value(v) {value = options.some(o => o.value === v) ? v : '';}, get options() {return options;}, replaceChildren(f) {options = f.items; value = options.length ? options[0].value : '';}}; };
  const $ = id => els[id] || (els[id] = Object.assign(id === 'play-saved-select' ? select() : {value: '', hidden: false, textContent: '', focused: false, focus() {this.focused = true;}}, {addEventListener(type, fn) {handlers[id + ':' + type] = fn;}}));
  for (const [id, value] of Object.entries(fields)) $(id).value = value;
  $('play-saved-note');
  const confirms = [], requests = [], trap = new Proxy({}, {get: () => () => {requests.push('api'); throw new Error('request made');}});
  const doc = {createDocumentFragment: () => ({items: [], append(...n) {this.items.push(...n);}})};
  const text = (id, value) => { $(id).textContent = value; }, show = (id, visible) => { $(id).hidden = !visible; }, node = (tag, value) => ({tag, textContent: value, value: ''});
  const body = src.slice(start, end) + change[0] + input[0] + manage[0] + '\nreturn {renderPicker, syncPicked, entries: () => pickerEntries, dirty: () => playDirty};';
  const h = {answer: true}, state = {settings: {server: fields.__saved_server || '', status_url: ''}}, confirm = async (title) => { confirms.push(title); return h.answer; };
  const run = new Function('$', 'text', 'show', 'node', 'savedServers', 'document', 'api', 'fetch', 'state', 'confirm', 'controls', 'let playDirty = false;\n' + body)($, text, show, node, () => list, doc, trap, () => {requests.push('fetch');}, state, confirm, () => {});
  return Object.assign(h, {els, handlers, requests, confirms, run, list});
}
const entry = (name, server, extra = {}) => ({name, server, status_url: '', ...extra});
test('picker options follow the saved list: a prompt first, one option per entry, local ones labelled', () => {
  const h = pickerHarness({entries: [entry('Friends', 'play.example.org:36100'), entry('Home', '192.0.2.2:36100', {local: true, status_url: 'https://relay.example.org/status'})], max: 64});
  h.run.renderPicker();
  const options = h.els['play-saved-select'].options;
  assert.deepEqual(options.map(o => [o.value, o.textContent]), [['', 'Choose a saved server'], ['0', 'Friends · play.example.org:36100'], ['1', 'Home · 192.0.2.2:36100 · local network address']]);
  assert.equal(h.els['play-saved-pick'].hidden, false); assert.equal(h.els['play-saved-empty'].hidden, true);
  assert.equal(h.els['play-saved-select'].value, '');
});
test('an empty saved list hides the picker and shows the empty note, with the prompt as the only option', () => {
  const h = pickerHarness({entries: [], max: 64});
  h.run.renderPicker();
  assert.equal(h.els['play-saved-pick'].hidden, true); assert.equal(h.els['play-saved-empty'].hidden, false);
  assert.deepEqual(h.els['play-saved-select'].options.map(o => o.value), ['']);
  const none = pickerHarness({}); none.run.renderPicker();
  assert.equal(none.els['play-saved-pick'].hidden, true); assert.equal(none.els['play-saved-empty'].hidden, false);
});
test('the picker is capped at the list maximum', () => {
  const h = pickerHarness({entries: [entry('a', 'a:1'), entry('b', 'b:1'), entry('c', 'c:1')], max: 2});
  h.run.renderPicker();
  assert.equal(h.els['play-saved-select'].options.length, 3);
});
test('the picker is not rebuilt for a check result, but is for a changed name, address, status URL or local flag', () => {
  const list = {entries: [entry('Friends', 'play.example.org:36100')], max: 64}, h = pickerHarness(list);
  h.run.renderPicker();
  const first = h.els['play-saved-select'].options;
  list.entries[0] = {...list.entries[0], status: 'reachable', checked_at: 5, rooms: 3}; h.run.renderPicker();
  assert.equal(h.els['play-saved-select'].options, first, 'a check result rebuilt the options');
  for (const change of [{name: 'Renamed'}, {server: 'other.example.org:36100'}, {status_url: 'https://relay.example.org/status'}, {local: true}]) {
    const before = h.els['play-saved-select'].options; list.entries[0] = {...list.entries[0], ...change}; h.run.renderPicker();
    assert.notEqual(h.els['play-saved-select'].options, before, JSON.stringify(change));
  }
});
test('choosing an entry fills the two fields, marks the form edited, and makes no request', async () => {
  const h = pickerHarness({entries: [entry('Friends', 'play.example.org:36100', {status_url: 'https://relay.example.org/status'}), entry('Plain', 'plain.example.org:36100')], max: 64}, {'play-server': 'old:1', 'play-status-url': 'https://old.example.org/status'});
  h.run.renderPicker();
  const select = h.els['play-saved-select'];
  select.value = '0'; await h.handlers['play-saved-select:change']();
  assert.equal(h.els['play-server'].value, 'play.example.org:36100'); assert.equal(h.els['play-status-url'].value, 'https://relay.example.org/status');
  assert.equal(h.run.dirty(), true); assert.match(h.els['play-saved-note'].textContent, /Filled in Friends with its status URL\. Nothing was contacted/);
  select.value = '1'; await h.handlers['play-saved-select:change']();
  assert.equal(h.els['play-status-url'].value, '', 'an entry without a status URL must clear the old one');
  assert.match(h.els['play-saved-note'].textContent, /cleared the status URL/);
  assert.deepEqual(h.requests, []);
});
test('choosing the prompt changes nothing and clears the note', async () => {
  const h = pickerHarness({entries: [entry('Friends', 'play.example.org:36100')], max: 64}, {'play-server': 'typed:1'});
  h.run.renderPicker(); h.els['play-saved-note'].textContent = 'stale';
  await h.handlers['play-saved-select:change']();
  assert.equal(h.els['play-server'].value, 'typed:1'); assert.equal(h.run.dirty(), false); assert.equal(h.els['play-saved-note'].textContent, ''); assert.deepEqual(h.requests, []);
});
test('choosing an entry asks first when typed text is neither saved nor in the settings, and keeps it on cancel', async () => {
  const h = pickerHarness({entries: [entry('Friends', 'play.example.org:36100')], max: 64}, {'play-server': 'typed:1', 'play-status-url': ''});
  h.run.renderPicker(); h.answer = false;
  h.els['play-saved-select'].value = '0'; await h.handlers['play-saved-select:change']();
  assert.equal(h.confirms.length, 1); assert.equal(h.els['play-server'].value, 'typed:1'); assert.equal(h.els['play-saved-select'].value, '');
  h.answer = true; h.els['play-saved-select'].value = '0'; await h.handlers['play-saved-select:change']();
  assert.equal(h.confirms.length, 2); assert.equal(h.els['play-server'].value, 'play.example.org:36100'); assert.deepEqual(h.requests, []);
});
test('the picker shows the matching entry, and the prompt once the fields are edited or no entry matches', () => {
  const h = pickerHarness({entries: [entry('A', 'a.example.org:1'), entry('B', 'b.example.org:1', {status_url: 'https://b.example.org/status'})], max: 64}, {'play-server': 'b.example.org:1', 'play-status-url': 'https://b.example.org/status'});
  h.run.renderPicker();
  assert.equal(h.els['play-saved-select'].value, '1');
  h.els['play-status-url'].value = ''; h.els['play-saved-note'].textContent = 'Filled in B'; h.run.syncPicked();
  assert.equal(h.els['play-saved-select'].value, '', 'the same address with a different status URL is a different target');
  assert.equal(h.els['play-saved-note'].textContent, '');
  h.els['play-server'].value = 'a.example.org:1'; h.run.syncPicked(); assert.equal(h.els['play-saved-select'].value, '0');
  h.els['play-server'].value = 'nobody:1'; h.run.syncPicked(); assert.equal(h.els['play-saved-select'].value, '');
});
test('a rebuild keeps the chosen entry by address even when its position moves, and drops it when removed', () => {
  const list = {entries: [entry('A', 'a.example.org:1'), entry('B', 'b.example.org:1')], max: 64}, h = pickerHarness(list, {'play-server': 'b.example.org:1'});
  h.run.renderPicker(); assert.equal(h.els['play-saved-select'].value, '1');
  list.entries = [entry('Z', 'z.example.org:1'), entry('A', 'a.example.org:1'), entry('B', 'b.example.org:1')]; h.run.renderPicker();
  assert.equal(h.els['play-saved-select'].value, '2');
  list.entries = [entry('A', 'a.example.org:1')]; h.run.renderPicker();
  assert.equal(h.els['play-saved-select'].value, '');
});
test('typing in the Play form resyncs the picker, but the picker own input event does not', () => {
  const h = pickerHarness({entries: [entry('A', 'a.example.org:1')], max: 64}, {'play-server': 'a.example.org:1'});
  h.run.renderPicker(); assert.equal(h.els['play-saved-select'].value, '0');
  h.els['play-server'].value = 'a.example.org:2'; h.handlers['play-form:input']({target: {id: 'play-server'}});
  assert.equal(h.els['play-saved-select'].value, ''); assert.equal(h.run.dirty(), true);
  h.els['play-server'].value = 'a.example.org:1'; h.run.syncPicked(); assert.equal(h.els['play-saved-select'].value, '0');
  h.els['play-server'].value = 'stale:9'; h.handlers['play-form:input']({target: {id: 'play-saved-select'}});
  assert.equal(h.els['play-saved-select'].value, '0', 'the picker input event fires before change and must not resync');
});
test('Manage saved servers moves focus to the heading and contacts nothing', () => {
  const h = pickerHarness({entries: [], max: 64});
  h.handlers['play-saved-manage:click']();
  assert.equal(h.els['servers-title'].focused, true); assert.equal(h.els['servers-title'].tabIndex, -1); assert.deepEqual(h.requests, []);
});
test('the picker is redrawn on every state read and resynced when the settings fields are filled', () => {
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  assert.match(js, /renderServers\(\); renderPicker\(\);/);
  assert.match(js, /text\('settings-dirty', [^\n]*\);\n    syncPicked\(\);/);
});
test('the picker markup sits in the Play form, starts empty and hidden-safe, and the heading it focuses is the saved-servers one', () => {
  const html = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/index.html'), 'utf8');
  assert.match(html, /<form id="play-form"[^>]*>\s*(?:<h2>[^<]*<\/h2>\s*)?<div class="saved-pick" id="play-saved">/);
  assert.match(html, /<select id="play-saved-select"><option value="">Choose a saved server<\/option><\/select>/);
  assert.match(html, /id="play-saved-empty" hidden>/); assert.match(html, /<button type="button" id="play-saved-manage">/);
  assert.match(html, /<h2 id="servers-title">Saved servers<\/h2>/);
});
test('inviteKind words each kind plainly and falls back to the cautious one', () => {
  assert.match(ui.inviteKind('loopback').note, /Only this computer/);
  assert.match(ui.inviteKind('link-local').note, /Other computers cannot reach it/);
  assert.match(ui.inviteKind('private').note, /same network, or on the same VPN/);
  assert.equal(ui.inviteKind('other').label, 'May be reachable from outside');
  assert.doesNotMatch(ui.inviteKind('other').note, /public address|your address is/i);
  for (const unknown of ['', 'weird', undefined, 'constructor', '__proto__']) assert.equal(ui.inviteKind(unknown), ui.inviteKind('other'));
});
test('inviteLoopbackOnly trusts the server answer and otherwise reads the bind', () => {
  const run = address => ({host: {running: true, address}});
  assert.equal(ui.inviteLoopbackOnly(run('127.0.0.1:36100'), null), true);
  assert.equal(ui.inviteLoopbackOnly(run('[::1]:36100'), {failed: true}), true);
  assert.equal(ui.inviteLoopbackOnly(run('0.0.0.0:36100'), null), false);
  assert.equal(ui.inviteLoopbackOnly(run('192.0.2.2:36100'), null), false);
  assert.equal(ui.inviteLoopbackOnly(run('127.0.0.2:36100'), {loopback_only: true}), true);
  assert.equal(ui.inviteLoopbackOnly(run('127.0.0.1:36100'), {loopback_only: false}), false);
  assert.equal(ui.inviteLoopbackOnly({host: {running: false, address: '127.0.0.1:36100'}}, null), false);
});
test('inviteWanted asks for addresses only on the Host page with a running host', () => {
  const state = {settings: {mode: 'host'}, host: {running: true, address: '0.0.0.0:36100', started_at: 7}};
  assert.equal(ui.inviteWanted(state, 'host'), '0.0.0.0:36100|7');
  for (const page of ['home', 'play', 'settings']) assert.equal(ui.inviteWanted(state, page), '');
  assert.equal(ui.inviteWanted({...state, host: {...state.host, running: false}}, 'host'), '');
  assert.equal(ui.inviteWanted({...state, settings: {mode: 'play'}}, 'host'), '');
  assert.equal(ui.inviteWanted({settings: {}, host: {running: true, address: 'x:1'}}, 'host'), '');
  assert.equal(ui.inviteWanted(null, 'host'), '');
  assert.notEqual(ui.inviteWanted({...state, host: {...state.host, started_at: 8}}, 'host'), ui.inviteWanted(state, 'host'));
});
test('the address list route is a known action, and the page never polls or fetches it from the state read', async () => {
  const calls = [];
  const api = ui.makeAPI(token, async (url, options) => {calls.push([url, options.method]); return json({addresses: []});});
  await api.post('/api/host/invite'); assert.deepEqual(calls, [['/api/host/invite', 'POST']]);
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  assert.equal([...js.matchAll(/api\.post\('\/api\/host\/invite'/g)].length, 1);
  assert.doesNotMatch(js, /setInterval\([^)]*[iI]nvite/);
  const read = js.slice(js.indexOf('async function readState'), js.indexOf('function friendAction'));
  assert.doesNotMatch(read, /[iI]nvite/);
});
test('the host invite markup has the ids the script uses, a status role for the warning, and no external address lookup', () => {
  const root = path.join(__dirname, '../app/internal/webui/assets'), html = fs.readFileSync(path.join(root, 'index.html'), 'utf8'), js = fs.readFileSync(path.join(root, 'app.js'), 'utf8');
  for (const id of ['host-invite', 'host-invite-bind', 'host-invite-warning', 'host-invite-list', 'host-invite-list-note', 'host-invite-copy-note', 'host-invite-refresh']) assert.match(html, new RegExp('id="' + id + '"'));
  assert.match(html, /id="host-invite-warning" role="status"/); assert.match(html, /id="host-invite-copy-note" role="status"/);
  assert.match(html, /id="host-invite" hidden/);
  assert.match(js, /Warning: only this computer can connect/);
  assert.doesNotMatch(js, /https?:\/\/(?!www\.w3\.org)/);
});

test('statusUptime says the time in words and not reported for anything odd', () => {
  assert.equal(ui.statusUptime(0), '0 seconds'); assert.equal(ui.statusUptime(1), '1 second'); assert.equal(ui.statusUptime(59), '59 seconds');
  assert.equal(ui.statusUptime(60), '1 minute'); assert.equal(ui.statusUptime(125), '2 minutes');
  assert.equal(ui.statusUptime(3600), '1 hour'); assert.equal(ui.statusUptime(3 * 3600 + 5 * 60), '3 hours 5 minutes');
  assert.equal(ui.statusUptime(2 * 86400 + 3600), '2 days 1 hour');
  for (const bad of [undefined, null, -1, NaN, Infinity, '5']) assert.equal(ui.statusUptime(bad), 'not reported');
});
test('statusRows shows missing fields as not reported and a reported zero as a number or no limit', () => {
  const rows = Object.fromEntries(ui.statusRows({clients: 0, rooms: 2, unlisted: 1, uptime_seconds: 90, limits: {max_rooms: 100, max_req_rate: 0}, refusals: {tcp_req_rate: 3}}));
  assert.equal(rows['Players online'], '0'); assert.equal(rows['Rooms on the public list'], '2'); assert.equal(rows['Running for (timed by this app)'], '1 minute');
  assert.equal(rows['Most rooms on the server'], '100'); assert.equal(rows['Most requests per second'], 'no limit'); assert.equal(rows['Most rooms per player'], 'not reported');
  assert.equal(rows['Requests turned away (too fast)'], '3'); assert.equal(rows['UDP packets dropped or turned away'], 'not reported');
  const none = ui.statusRows({clients: null, limits: null, refusals: null});
  assert.ok(none.length >= 10); assert.equal(none[0][1], 'not reported'); assert.ok(none.every(r => r[1] === 'not reported'));
  assert.equal(ui.statusRows(null).length, none.length);
});
test('statusSummary says the limits and uptime in plain words', () => {
  const sum = ui.statusSummary;
  assert.equal(sum({limits: {max_rooms: 0, max_player_rooms: 4, max_conns_per_addr: 64}, uptime_seconds: 3 * 3600}), 'This server says it allows any number of rooms in all, 4 rooms per player and 64 connections per address. The app has timed it up for 3 hours.');
  assert.equal(sum({limits: {max_player_rooms: 1, max_conns_per_addr: 1}}), 'This server says it allows 1 room per player and 1 connection per address.');
  assert.equal(sum({limits: {max_player_rooms: 0}}), 'This server says it allows any number of rooms per player.');
  assert.equal(sum({limits: {max_rooms: 1}, uptime_seconds: 1}), 'This server says it allows 1 room in all. The app has timed it up for 1 second.');
  assert.equal(sum({uptime_seconds: 90}), 'The app has timed it up for 1 minute.');
  assert.equal(sum({limits: {max_rooms: 2.5, max_player_rooms: 4, max_conns_per_addr: 0.5}}), 'This server says it allows 4 rooms per player.');
  assert.equal(sum({limits: {max_rooms: 1.5}, uptime_seconds: 60}), 'The app has timed it up for 1 minute.');
  for (const bad of [null, {}, {limits: null}, {limits: {max_rooms: -1, max_player_rooms: '4', max_conns_per_addr: NaN}}]) assert.equal(sum(bad), '');
});
test('statusKey changes when the host stops or restarts', () => {
  const run = {host: {running: true, address: '127.0.0.1:36100', started_at: 5}};
  assert.equal(ui.statusKey(run), '127.0.0.1:36100|5');
  assert.notEqual(ui.statusKey({host: {...run.host, started_at: 6}}), ui.statusKey(run));
  assert.equal(ui.statusKey({host: {...run.host, running: false}}), ''); assert.equal(ui.statusKey(null), '');
});
test('host status is a known route, read only from the button, never polled or loaded with the state', async () => {
  const calls = [];
  const api = ui.makeAPI(token, async (url, options) => {calls.push([url, options.method]); return json({clients: 1});});
  await api.post('/api/host/status'); assert.deepEqual(calls, [['/api/host/status', 'POST']]);
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  assert.equal([...js.matchAll(/api\.post\('\/api\/host\/status'/g)].length, 1);
  assert.equal([...js.matchAll(/loadHostStatus\(/g)].length, 2); // its definition and the button handler
  assert.match(js, /\$\('host-status-refresh'\)\.addEventListener\('click'/);
  assert.doesNotMatch(js, /setInterval\([^)]*[sS]tatus/);
  const read = js.slice(js.indexOf('async function readState'), js.indexOf('function friendAction'));
  assert.doesNotMatch(read, /[hH]ostStatus/);
});
test('the host status caveat excepts the running time, which the app timed itself', () => {
  const html = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/index.html'), 'utf8');
  assert.match(html, /has not checked it, except the running time, which this app timed itself\./);
});
test('the host status markup has the ids the script uses, a status role for the note, and no external address', () => {
  const root = path.join(__dirname, '../app/internal/webui/assets'), html = fs.readFileSync(path.join(root, 'index.html'), 'utf8'), js = fs.readFileSync(path.join(root, 'app.js'), 'utf8');
  for (const id of ['host-status', 'host-status-title', 'host-status-note', 'host-status-list', 'host-status-summary', 'host-status-refresh']) assert.match(html, new RegExp('id="' + id + '"'));
  assert.match(html, /id="host-status-note" role="status"/); assert.match(html, /id="host-status" hidden/); assert.match(html, />Host status</); assert.match(html, />Refresh status</);
  assert.match(js, /Read at /); assert.doesNotMatch(js, /https?:\/\/(?!www\.w3\.org)/);
});

test('the host status button is guarded, discards a read from an earlier run, and never shows a raw error', () => {
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  const handler = js.slice(js.indexOf("$('host-status-refresh').addEventListener"), js.indexOf("$('host-invite-list').addEventListener"));
  assert.match(handler, /hostStatusBusy/); assert.match(handler, /!authenticated/); assert.match(handler, /stopped/); assert.match(handler, /hosting\(state\.settings\.mode\)/);
  const load = js.slice(js.indexOf('async function loadHostStatus'), js.indexOf('function renderHostStatus'));
  assert.match(load, /hostStatusKey === key && !stopped/); assert.doesNotMatch(load, /error\.message/);
  const render = js.slice(js.indexOf('function renderHostStatus'), js.indexOf('const NEXT_STEP'));
  assert.match(render, /show\('host-status', !!key\)/); assert.match(render, /key !== hostStatusKey/); assert.match(render, /setAttribute\('aria-disabled', String\(hostStatusBusy\)\)/);
  assert.match(render, /not a live view/); assert.match(render, /Nothing has been read yet/);
  assert.match(js, /renderInvite\(\); renderHostStatus\(\);/);
});

test('lanPortFrom reads a typed port and gives 0 for anything the app should decide itself', () => {
  assert.equal(ui.lanPortFrom('play.example.org:36100'), 36100); assert.equal(ui.lanPortFrom(' 192.0.2.7:4242 '), 4242);
  assert.equal(ui.lanPortFrom('[::1]:9000'), 9000); assert.equal(ui.lanPortFrom(':7'), 7);
  for (const none of ['', 'host', 'host:', 'host:0', 'host:65536', 'host:123456', 'host:12a', 'a:b:80', undefined, null]) assert.equal(ui.lanPortFrom(none), 0, String(none));
});
test('lanRows is capped, cleaned and says what each server called itself', () => {
  const rows = ui.lanRows([{address: '192.0.2.7:36100', name: 'Friend box', players: 3, version: '0.9.0'}, {address: '192.0.2.8:36100', name: '', players: 1, version: ''}, {address: '192.0.2.9:36100', name: 'ev\u0000il‮', players: 'x'}, {address: ''}, null, {name: 'no address'}]);
  assert.deepEqual(rows.map(r => r.address), ['192.0.2.7:36100', '192.0.2.8:36100', '192.0.2.9:36100']);
  assert.equal(rows[0].label, 'Friend box · 3 players · version 0.9.0');
  assert.equal(rows[1].label, 'unnamed server · 1 player');
  assert.equal(rows[2].label, 'evil');
  const many = Array.from({length: 40}, (_, i) => ({address: '192.0.2.' + i + ':1', name: 'n', players: 0, version: ''}));
  assert.equal(ui.lanRows(many).length, 16);
  for (const bad of [undefined, null, 'x', {}, 5]) assert.deepEqual(ui.lanRows(bad), []);
});
test('lanNote says nothing before a search and does not promise a server after an empty one', () => {
  assert.equal(ui.lanNote(false, 0), ''); assert.equal(ui.lanNote(false, 3), '');
  assert.match(ui.lanNote(true, 0), /No server answered/); assert.match(ui.lanNote(true, 0), /does not cross a router/);
  assert.match(ui.lanNote(true, 1), /^1 server answered/); assert.match(ui.lanNote(true, 2), /^2 servers answered/);
  assert.match(ui.lanNote(true, 2), /nothing is saved until you press Save/); assert.match(ui.lanNote(true, 2), /not verified/);
});
test('the LAN search is a known POST route and nothing else under that prefix is reachable', async () => {
  const calls = [], api = ui.makeAPI(token, async (url, options) => {calls.push([url, options.method, options.body]); return json({settings: {mode: 'play'}, lan: []});});
  await api.post('/api/lan/find', {}); await api.post('/api/lan/find', {port: 4242});
  assert.deepEqual(calls, [['/api/lan/find', 'POST', '{}'], ['/api/lan/find', 'POST', '{"port":4242}']]);
  for (const other of ['/api/lan', '/api/lan/', '/api/lan/find/', '/api/lan/find?x=1', '/api/lan/other']) await assert.rejects(api.post(other, {}), /Unsupported/);
  assert.equal(calls.length, 2);
});
test('the LAN search is sent only after the confirm sentence, never polled and never loaded with the state', () => {
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  assert.equal([...js.matchAll(/api\.post\('\/api\/lan\/find'/g)].length, 1);
  assert.equal([...js.matchAll(/findOnLan\b/g)].length, 2); // its definition and the Send handler
  const find = js.slice(js.indexOf("$('lan-find').addEventListener"), js.indexOf("$('lan-cancel').addEventListener"));
  assert.match(find, /lanConfirming = true/); assert.doesNotMatch(find, /api\.|action\(/);
  assert.match(js, /\$\('lan-go'\)\.addEventListener\('click', \(\) => \{ if \(lanSearching\) return; if \(busy\) \{[^}]*\} action\(findOnLan/);
  assert.match(js, /\$\('lan-confirm'\)\.addEventListener\('keydown'[^\n]*Escape/);
  assert.doesNotMatch(js, /setInterval\([^)]*[lL]an/);
  const read = js.slice(js.indexOf('async function readState'), js.indexOf('function friendAction'));
  assert.doesNotMatch(read, /[lL]an(Find|Asked)|findOnLan/);
  assert.doesNotMatch(js, /window\.confirm|[^.\w]confirm\(\s*['"]Find/);
});
test('the Use button only fills the server box; nothing is saved or sent', () => {
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  const use = js.slice(js.indexOf("$('lan-list').addEventListener"), js.indexOf("$('host-invite-refresh').addEventListener"));
  assert.match(use, /\$\('play-server'\)\.value = button\.dataset\.lanUse/); assert.match(use, /playDirty = true/);
  assert.doesNotMatch(use, /api\.|action\(|saveSettings|fetch\(/);
  assert.match(use, /Nothing was saved, and that server was not contacted/);
});
test('a settings save or using a saved server forgets that a search was made', () => {
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  const save = js.slice(js.indexOf('async function saveSettings'), js.indexOf('// What the last check found'));
  assert.match(save, /api\.post\('\/api\/settings'[^\n]*lanAsked = false/);
  const use = js.slice(js.indexOf('async function useServer'), js.indexOf('async function removeServer'));
  assert.match(use, /lanAsked = false/);
});
test('the LAN panel markup has the ids the script uses, a status role, a hidden confirm and no external address', () => {
  const root = path.join(__dirname, '../app/internal/webui/assets'), html = fs.readFileSync(path.join(root, 'index.html'), 'utf8'), js = fs.readFileSync(path.join(root, 'app.js'), 'utf8');
  for (const id of ['lan-panel', 'lan-title', 'lan-find', 'lan-confirm', 'lan-go', 'lan-cancel', 'lan-status', 'lan-list']) assert.match(html, new RegExp('id="' + id + '"'));
  assert.match(html, /id="lan-status" role="status" aria-live="polite"/); assert.match(html, /id="lan-confirm" hidden/);
  assert.match(html, />Find on my network \(broadcasts to this subnet\)</);
  assert.match(html, /id="lan-find" data-mutates/); assert.match(html, /id="lan-go" data-mutates/);
  // The panel sits on the Play page, ahead of the saved servers.
  const play = html.indexOf('id="page-play"'), panel = html.indexOf('id="lan-panel"'), saved = html.indexOf('id="servers-panel"');
  assert.ok(play > 0 && play < panel && panel < saved);
  assert.doesNotMatch(js, /https?:\/\/(?!www\.w3\.org)/);
});
test('the LAN search handler does not fall into another route', () => {
  const root = path.join(__dirname, '../app/internal/webui'), go = fs.readFileSync(path.join(root, 'actions.go'), 'utf8');
  const start = go.indexOf('case "/api/lan/find":'), next = go.indexOf('case "/api/shutdown":');
  assert.ok(start > 0 && next > start, 'the shutdown case must follow as its own case');
  assert.doesNotMatch(go.slice(start, next), /host\.Stop|s\.cancel\(\)/);
  assert.equal([...go.matchAll(/case "\/api\/shutdown":/g)].length, 1);
});
test('doctorWord words each result with a glyph and treats an unknown one as could not tell, never OK', () => {
  assert.deepEqual(ui.doctorWord('pass'), ['✓ OK', 'tone-good']);
  assert.deepEqual(ui.doctorWord('warn'), ['! Check', 'tone-warn']);
  assert.deepEqual(ui.doctorWord('fail'), ['✕ Problem', 'tone-alert']);
  assert.deepEqual(ui.doctorWord('unknown'), ['? Could not tell', '']);
  assert.deepEqual(ui.doctorWord('skipped'), ['– Not tried', '']);
  for (const odd of ['', 'ok', 'toString', '__proto__', undefined, null]) assert.deepEqual(ui.doctorWord(odd), ui.doctorWord('unknown'));
  for (const r of ['pass', 'warn', 'fail', 'unknown', 'skipped']) assert.match(ui.doctorWord(r)[0], /^\S+ \w/, 'a glyph and a word, not colour alone');
});
test('doctorSteps cleans and bounds what it shows and keeps the order', () => {
  assert.deepEqual(ui.doctorSteps(null), []); assert.deepEqual(ui.doctorSteps({steps: 'x'}), []);
  const steps = ui.doctorSteps({steps: [
    {title: 'Server address', result: 'pass', detail: 'ok‮', advice: []},
    {title: 'UDP probe', result: 'bogus', detail: 'x'.repeat(5000), advice: ['a', '', 'b\u0007', 7]},
    null, {result: 'pass'},
    ...Array.from({length: 10}, (_, i) => ({title: 'extra ' + i, result: 'pass', detail: '', advice: null}))
  ]});
  assert.equal(steps[0].title, 'Server address'); assert.equal(steps[0].detail, 'ok'); assert.equal(steps[0].result, 'pass');
  assert.equal(steps[1].result, 'unknown'); assert.equal(steps[1].detail.length, 1200); assert.deepEqual(steps[1].advice, ['a', 'b', '7']);
  assert.ok(steps.length <= 8); assert.deepEqual(steps[2].advice, []);
});
test('doctorNote says what will be checked, that it runs, its summary, or why it could not run', () => {
  assert.match(ui.doctorNote(null, false, ''), /Save a game server address first/);
  assert.match(ui.doctorNote(null, false, 'play.example.org:36100'), /Not run yet.*play\.example\.org:36100/);
  assert.match(ui.doctorNote(null, true, 'play.example.org:36100'), /Checking play\.example\.org:36100.*15 seconds/);
  assert.equal(ui.doctorNote({summary: 'Found a problem at "UDP probe".'}, false, 'a:1'), 'Found a problem at "UDP probe".');
  assert.equal(ui.doctorNote({error: 'Another app action is still running'}, false, 'a:1'), 'Another app action is still running');
});
test('the doctor is a known POST route and nothing else under that prefix is reachable', async () => {
  const calls = [], api = ui.makeAPI(token, async (url, options) => {calls.push([url, options.method, options.body]); return json({steps: []});});
  await api.post('/api/doctor', {title: 'NPWR00860_00'});
  assert.deepEqual(calls, [['/api/doctor', 'POST', '{"title":"NPWR00860_00"}']]);
  for (const other of ['/api/doctor/', '/api/doctor?x=1', '/api/doctor/run', '/api/doctors']) await assert.rejects(api.post(other, {}), /Unsupported/);
  assert.equal(calls.length, 1);
});
test('the doctor runs only from its button, is never polled or loaded with the state, and sends no address of its own', () => {
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  assert.equal([...js.matchAll(/api\.post\('\/api\/doctor'/g)].length, 1);
  assert.match(js, /api\.post\('\/api\/doctor', \{title: \$\('play-title-id'\)\.value\.trim\(\)\}\)/, 'the request holds only the Play title ID: the server reads the saved address');
  assert.equal([...js.matchAll(/runDoctor\b/g)].length, 2); // its definition and the button handler
  assert.match(js, /\$\('doctor-run'\)\.addEventListener\('click', \(\) => \{ if \(doctorRunning[^\n]*action\(runDoctor, null\)/);
  assert.doesNotMatch(js, /setInterval\([^)]*[dD]octor/);
  const read = js.slice(js.indexOf('async function readState'), js.indexOf('function friendAction'));
  assert.doesNotMatch(read, /[dD]octor/);
  assert.match(js, /\$\('doctor-run'\)\.disabled = blocked \|\| !state\.settings\.server/);
  const render = js.slice(js.indexOf('function renderDoctor'), js.indexOf('const NEXT_STEP'));
  assert.match(render, /doctorServer !== server\) doctor = null/, 'an answer for another server is dropped');
  assert.doesNotMatch(render, /api\.|fetch\(/);
});
test('the doctor markup sits on the Play page with real buttons, a labelled report and status roles', () => {
  const root = path.join(__dirname, '../app/internal/webui/assets'), html = fs.readFileSync(path.join(root, 'index.html'), 'utf8'), css = fs.readFileSync(path.join(root, 'app.css'), 'utf8');
  for (const id of ['doctor-panel', 'doctor-title', 'doctor-run', 'doctor-status', 'doctor-list', 'doctor-report-box', 'doctor-report', 'doctor-copy', 'doctor-copy-note']) assert.match(html, new RegExp('id="' + id + '"'));
  assert.match(html, /<button type="button" id="doctor-run" data-mutates>Run connection doctor<\/button>/);
  assert.match(html, /<button type="button" id="doctor-copy">Copy report<\/button>/);
  assert.match(html, /<label>Report to copy when asking for help<textarea id="doctor-report" readonly/);
  assert.match(html, /id="doctor-status" role="status" aria-live="polite"/); assert.match(html, /id="doctor-copy-note" role="status"/);
  assert.match(html, /id="doctor-report-box" hidden/);
  const play = html.indexOf('id="page-play"'), panel = html.indexOf('id="doctor-panel"'), lan = html.indexOf('id="lan-panel"');
  assert.ok(play > 0 && play < panel && panel < lan);
  assert.match(css, /#doctor-report\{[^}]*width:100%[^}]*min-width:0/); assert.match(css, /\.doctor-step p\{[^}]*overflow-wrap:anywhere/);
});
test('the doctor route sits in its own case, reads only the saved server and checks the title it is sent', () => {
  const go = fs.readFileSync(path.join(__dirname, '../app/internal/webui/actions.go'), 'utf8');
  const start = go.indexOf('case "/api/doctor":'), next = go.indexOf('case "/api/shutdown":');
  assert.ok(start > 0 && next > start);
  const body = go.slice(start, next);
  assert.match(body, /s\.role\(false\)/); assert.match(body, /decode\(r, &q\)/); assert.match(body, /Title string `json:"title"`/); assert.match(body, /validDoctorTitle\(q\.Title\)/); assert.match(body, /s\.file\.Settings\.Server/);
  assert.match(body, /s\.games\.titleFor\(server, statusURL\)/); assert.doesNotMatch(body, /Server *string `json/);
  assert.doesNotMatch(body, /host\.Stop|s\.cancel\(\)|config\.Save/);
});
test('Home is the first page, every nav button has its page, and the status words carry a glyph', () => {
  const root = path.join(__dirname, '../app/internal/webui/assets'), html = fs.readFileSync(path.join(root, 'index.html'), 'utf8'), js = fs.readFileSync(path.join(root, 'app.js'), 'utf8');
  const nav = [...html.matchAll(/<button[^>]* data-page="([a-z]+)"[^>]*>/g)].map(m => m[1]);
  for (const page of new Set(nav)) assert.match(html, new RegExp('<section id="page-' + page + '" class="page"'), page);
  assert.ok(nav.includes('home') && !nav.includes('overview'));
  assert.doesNotMatch(html, /page-overview|overview-title/);
  assert.match(html, /<button type="button" data-page="home">Home<\/button>/);
  assert.match(js, /currentPage = 'home'/);
  assert.doesNotMatch(js, /'overview'/);
  assert.equal(ui.statusWord('reachable'), '● Reachable');
  assert.equal(ui.statusWord('unavailable'), '✕ Unavailable');
  assert.equal(ui.statusWord(''), '○ Not checked');
  assert.equal(ui.hostWord(true), '● Running');
  assert.equal(ui.hostWord(false), '○ Not running');
});

test('saved-server status and ping words carry a tone and never rely on colour', () => {
  assert.equal(ui.statusTone('reachable'), 'tone-good');
  assert.equal(ui.statusTone('unavailable'), 'tone-alert');
  assert.equal(ui.statusTone(''), '');
  assert.equal(ui.pingWord(18.4), '18 ms · Fast');
  assert.equal(ui.pingWord(99.4), '99 ms · Fast');
  assert.equal(ui.pingWord(100), '100 ms · OK');
  assert.equal(ui.pingWord(249), '249 ms · OK');
  assert.equal(ui.pingWord(250), '250 ms · Slow');
  assert.equal(ui.pingWord(0), '');
  assert.equal(ui.pingWord(undefined), '');
  assert.equal(ui.pingTone(18), 'tone-good');
  assert.equal(ui.pingTone(120), 'tone-warn');
  assert.equal(ui.pingTone(900), 'tone-alert');
  assert.equal(ui.pingTone(0), '');
  const html = fs.readFileSync(path.join(__dirname, '..', 'app', 'internal', 'webui', 'assets', 'index.html'), 'utf8');
  assert.match(html, /<th scope="col">Status<\/th><th scope="col">Last check<\/th><th scope="col">Ping<\/th><th scope="col">Rooms<\/th>/);
});

test('Play and Home show the last check\'s ping as a rounded word, only when reachable', () => {
  const js = fs.readFileSync(path.join(__dirname, '..', 'app', 'internal', 'webui', 'assets', 'app.js'), 'utf8');
  assert.match(js, /const ping = p\.status === 'reachable' \? pingWord\(p\.round_trip_ms\) : '';/);
  assert.match(js, /text\('overview-play-note', [^\n]*' · Ping ' \+ ping/);
  assert.match(js, /text\('play-check-time', [^\n]*' · Ping ' \+ ping/);
  assert.doesNotMatch(js, /p\.round_trip_ms \+ ' ms'/);
});

test('filterRooms narrows by title or room id and free slots; nowPlaying totals players', () => {
  const rooms = [{id: 'R1', title: 'Alpha Race', current: 2, max: 4}, {id: 'zed9', title: 'Beta', current: 4, max: 4}, {id: 'R3', title: 'alpha duel', current: 0, max: 2}];
  assert.equal(ui.filterRooms(rooms, '', false).length, 3);
  assert.deepEqual(ui.filterRooms(rooms, ' ALPHA ', false).map(r => r.id), ['R1', 'R3']);
  assert.deepEqual(ui.filterRooms(rooms, 'zed', false).map(r => r.id), ['zed9']);
  assert.deepEqual(ui.filterRooms(rooms, '', true).map(r => r.id), ['R1', 'R3']);
  assert.deepEqual(ui.filterRooms(rooms, 'beta', true), []);
  assert.deepEqual(ui.filterRooms(null, 'x', true), []);
  assert.deepEqual(ui.nowPlaying(rooms), {players: 6, rooms: 3});
  assert.deepEqual(ui.nowPlaying([]), {players: 0, rooms: 0});
  assert.equal(ui.nowPlaying(undefined), null);
  assert.equal(ui.nowPlayingWords(null), 'Not checked');
  assert.equal(ui.nowPlayingWords({players: 12, rooms: 3}), '12 players in 3 rooms (from the last check)');
  assert.equal(ui.nowPlayingWords({players: 1, rooms: 1}), '1 player in 1 room (from the last check)');
});
test('room filter and now-playing ids exist and the filter sits outside the play form', () => {
  const html = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/index.html'), 'utf8');
  for (const id of ['rooms-filter', 'rooms-filter-text', 'rooms-filter-free', 'rooms-filter-note', 'overview-now-playing']) assert.match(html, new RegExp('id="' + id + '"'));
  const form = html.slice(html.indexOf('id="play-form"'), html.indexOf('</form>', html.indexOf('id="play-form"')));
  assert.doesNotMatch(form, /rooms-filter/);
});

test('nowPlayingLine counts only a reachable check that read a room list', () => {
  const room = {id: 'a', current: 2, max: 4}, none = 'No room list from the last check';
  assert.equal(ui.nowPlayingLine(null), 'Not checked');
  assert.equal(ui.nowPlayingLine({status: 'unchecked'}), 'Not checked');
  assert.equal(ui.nowPlayingLine({status: 'unavailable', checked_at: 1, rooms: []}), none);
  assert.equal(ui.nowPlayingLine({status: 'reachable', checked_at: 1, source: 'game_connection', titled: false, rooms: []}), none);
  assert.equal(ui.nowPlayingLine({status: 'reachable', checked_at: 1, source: 'status_page', rooms: []}), '0 players in 0 rooms (from the last check)');
  assert.equal(ui.nowPlayingLine({status: 'reachable', checked_at: 1, source: 'game_connection', titled: true, rooms: [room]}), '2 players in 1 room (from the last check)');
  assert.equal(ui.nowPlayingLine({status: 'reachable', checked_at: 1, source: 'status_page', rooms: [room, {...room, current: 1}]}), '3 players in 2 rooms (from the last check)');
  assert.equal(ui.nowPlayingLine({status: 'reachable', checked_at: 1, source: 'status_page', rooms: [{...room, current: 1}]}), '1 player in 1 room (from the last check)');
});

test('filterRooms is pure and the filter row is outside the play form', () => {
  assert.deepEqual(ui.filterRooms([{id: 'x', title: 'T', current: 0, max: 1}], 't', true).map(r => r.id), ['x']);
  const html = fs.readFileSync(path.join(__dirname, '..', 'app/internal/webui/assets/index.html'), 'utf8');
  const form = html.slice(html.indexOf('<form id="play-form"'), html.indexOf('</form>', html.indexOf('<form id="play-form"')));
  assert.ok(!form.includes('rooms-filter'));
});

test('Home has a Check button and a Stop host button that reuse the Play and Host handlers', () => {
  const root = path.join(__dirname, '../app/internal/webui/assets'), html = fs.readFileSync(path.join(root, 'index.html'), 'utf8'), js = fs.readFileSync(path.join(root, 'app.js'), 'utf8');
  assert.match(html, /<button type="button" id="overview-check" data-mutates>Check<\/button>/);
  assert.match(html, /<button type="button" id="overview-host-stop" data-mutates hidden>Stop host<\/button>/);
  assert.match(js, /submit\('play-form', playCheck\);/);
  const handler = js.slice(js.indexOf("$('overview-check').addEventListener"));
  assert.match(handler, /homeCheckGate\(playDirty, \$\('play-form'\)\.checkValidity\(\)\) === 'check'\) \{ action\(playCheck\)/);
  assert.match(handler.slice(0, 500), /navigate\('play'\); message\('The Play page has unsaved or incomplete edits\. Press Save & check server there\.'\)/);
  assert.match(js, /\$\('host-stop'\)\.addEventListener\('click', \(\) => action\(stopOwnedHost\)\)/);
  assert.match(js, /\$\('overview-host-stop'\)\.addEventListener\('click', \(\) => action\(stopOwnedHost\)\)/);
  assert.match(js, /const stopOwnedHost = async \(\) => await confirm\('Stop your hosted server\?'/);
  assert.match(js, /\$\('overview-host-stop'\)\.hidden = !state\.host\.running/);
  assert.equal((js.match(/'\/api\/host\/stop'/g) || []).length, 2); // the route list and the one shared handler
});

test('homeCheckGate checks only a clean, valid Play form and otherwise sends the person to Play', () => {
  assert.equal(ui.homeCheckGate(false, true), 'check');
  assert.equal(ui.homeCheckGate(true, true), 'go-play');
  assert.equal(ui.homeCheckGate(false, false), 'go-play');
  assert.equal(ui.homeCheckGate(true, false), 'go-play');
});

// Run the browser helpers against a small fake DOM, as in the saved-server picker tests.
function watchedServersHarness(partners, {title = '', games = [], settings} = {}) {
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  const cut = (start, end) => {
    const i = js.indexOf(start), j = js.indexOf(end, i + start.length);
    assert.ok(i >= 0 && j > i, 'missing browser helper: ' + start);
    return js.slice(i, j);
  };
  const element = tag => ({
    tag, textContent: '', children: [], dataset: {}, events: {}, attributes: {}, value: '', hidden: false, open: false,
    append(...children) { this.children.push(...children); },
    setAttribute(name, value) { this.attributes[name] = String(value); },
    focus() { doc.activeElement = this; },
    replaceChildren(fragment) { this.children = fragment.children; },
    addEventListener(event, run) { this.events[event] = run; },
    set innerHTML(_) { assert.fail('room feed must be rendered as text'); }
  });
  const doc = {createElement: element, createDocumentFragment: () => element('fragment'), activeElement: null};
  const panel = element('section'), list = element('div'), input = element('input');
  input.value = title;
  const elements = {'watched-servers': panel, 'watched-servers-list': list, 'play-title-id': input};
  const requests = [], state = {partners, games: {entries: games}, settings};
  const api = ui.makeAPI(token, async (url, options) => {
    requests.push({url, method: options.method, body: JSON.parse(options.body)});
    return json({settings: {}});
  });
  const body = [
    "let playDirty = false, settingsDirty = false, lanAsked = false, lanMessage = '';",
    "const show = (id, visible) => { $(id).hidden = !visible; };",
    cut('const node =', 'let state,'),
    cut('const ref =', 'let editingServer'),
    cut('function serverButton(', '// One line per server'),
    cut('const savedGames =', 'function gameButton'),
    cut('let partnersKey', 'function renderPlay'),
    cut('async function useServer(', 'async function removeServer'),
    'return renderPartners;'
  ].join('\n');
  const render = new Function('$', 'document', 'state', 'api', 'action', 'message', 'confirm', 'clean', 'ageWords', 'statusWord', 'statusTone', 'buildWords', 'memberLabels', body)(
    id => elements[id], doc, state, api, run => run(), () => {}, () => assert.fail('unexpected confirmation'),
    ui.clean, ui.ageWords, ui.statusWord, ui.statusTone, ui.buildWords, ui.memberLabels
  );
  const all = (root = list) => [root, ...root.children.flatMap(child => all(child))];
  render();
  return {panel, state, requests, render, input, all, doc, tagged: tag => all().filter(n => n.tag === tag)};
}
const watchedRoom = (extra = {}) => ({
  id: 1, title: 'NPWR00001_00', label: 'Example game', max: 4, current: 2, members: ['One', 'Two'], age: '12s', ...extra
});
const watchedFeed = (extra = {}) => ({
  name: 'Friends', server: 'play.example.org:36100', status_url: 'https://status.example.org',
  status: 'reachable', checked_at: 0, clients: 7, rooms: [watchedRoom()], more: false, ...extra
});

test('other saved servers is a hidden Play panel until there is a watched feed', () => {
  const html = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/index.html'), 'utf8');
  const markup = html.slice(html.indexOf('id="page-play"'), html.indexOf('id="page-host"'));
  assert.match(markup, /id="watched-servers" aria-labelledby="watched-servers-title" hidden/);
  assert.match(markup, />Other servers you saved<\/h2>/);
  assert.match(markup, /A server you watch sees an ordinary request from your address, like a website\./);
  const h = watchedServersHarness([]);
  assert.equal(h.panel.hidden, true);
  assert.equal(watchedServersHarness().panel.hidden, true);
  h.state.partners = [watchedFeed({status: 'not_checked', rooms: []})];
  h.render();
  assert.equal(h.panel.hidden, false);
  h.state.partners = [];
  h.render();
  assert.equal(h.panel.hidden, true);
  assert.equal(h.tagged('section').length, 0);
  assert.deepEqual(h.requests, []);
});

test('watched servers show each status word and give old rooms a muted style and check age', () => {
  const h = watchedServersHarness([
    watchedFeed(),
    watchedFeed({status: 'out_of_date', checked_at: Date.now() - 5 * 60 * 1000}),
    watchedFeed({status: 'unavailable', rooms: []}),
    watchedFeed({status: 'not_checked', rooms: []})
  ]);
  const status = h.tagged('section').map(section => section.children[0].children[1].textContent);
  assert.deepEqual(status, ['● Reachable', '◐ Out of date · 5 min ago', '✕ Not available', '○ Not checked']);
  assert.equal(h.tagged('ul').length, 2);
  assert.match(h.tagged('ul')[1].className, /watched-rooms-stale/);
});

test('room labels are literal text, unknown IDs are small, and room counts, age and overflow are shown', () => {
  const label = '<b>Example game</b>';
  const h = watchedServersHarness([watchedFeed({
    rooms: [watchedRoom({label}), watchedRoom({id: 2, title: 'MYSTERY', label: 'MYSTERY'})], more: true
  })]);
  assert.deepEqual(h.tagged('h3').map(n => n.textContent), ['Friends']);
  assert.ok(h.tagged('span').some(n => n.textContent === label));
  assert.deepEqual(h.tagged('small').map(n => n.textContent), ['MYSTERY']);
  const texts = h.all().map(n => n.textContent);
  for (const value of ['2 games being played, 7 players', '2 of 4 players', '12s', 'and more']) assert.ok(texts.includes(value), value);
  assert.equal(watchedServersHarness([watchedFeed()]).all().some(n => n.textContent === 'and more'), false);
});

test('room members stay inside a closed disclosure and it stays open when the feed updates', () => {
  const h = watchedServersHarness([watchedFeed({rooms: [watchedRoom({members: ['<em>One</em>', 'Two']})]})]);
  const [details] = h.tagged('details');
  assert.equal(details.open, false);
  assert.deepEqual(details.children.map(n => n.tag), ['summary', 'p']);
  assert.deepEqual(details.children[1].children.map(n => [n.className, n.textContent]), [['member', ''], [undefined, ', '], ['member', '']]);
  assert.deepEqual(details.children[1].children.filter(n => n.className === 'member').map(m => m.children.map(n => n.textContent)), [['?em?One??em?'], ['Two']]);
  assert.equal(h.all().filter(n => n.textContent.includes('<em>')).length, 0);
  details.open = true;
  h.state.partners[0].rooms[0].age = '18s';
  h.render();
  assert.equal(h.tagged('details')[0].open, true);
});

test('matching Play and saved game IDs show one Play there button with the combined player count', () => {
  const h = watchedServersHarness([watchedFeed({
    rooms: [watchedRoom(), watchedRoom({id: 2, title: 'NPWR00002_00', current: 17, max: 20}), watchedRoom({id: 3, title: 'OTHER'})]
  })], {title: 'NPWR00001_00', games: [{title_id: 'NPWR00001_00', name: 'My first game'}, {title_id: 'NPWR00002_00', name: 'My second game'}]});
  assert.deepEqual(h.tagged('button').map(n => n.textContent), ['Play there']);
  const texts = h.tagged('span').map(n => n.textContent);
  for (const value of ['My second game', '17 of 20 players', 'Also 19 players on Friends.']) assert.ok(texts.includes(value), value);
});

test('Play there makes only the existing Use request for the exact saved server pair', async () => {
  const first = watchedFeed(), second = watchedFeed({status_url: 'https://other.example.org'});
  const h = watchedServersHarness([first, second], {title: 'NPWR00001_00'});
  assert.deepEqual(h.requests, []);
  await h.tagged('button')[1].events.click();
  assert.deepEqual(h.requests, [{
    url: '/api/servers/use', method: 'POST', body: {server: second.server, status_url: second.status_url}
  }]);
});

test('a label or partial ID match gives no Play there hint or button', () => {
  const h = watchedServersHarness([watchedFeed()], {title: 'NPWR00001', games: [{name: 'Example game'}]});
  assert.equal(h.tagged('button').length, 0);
  assert.equal(h.all().some(n => n.textContent.startsWith('Also ')), false);
  h.input.value = 'NPWR00001_00';
  h.render();
  assert.equal(h.tagged('button').length, 1);
});

test('the watched servers block adds no polling, sounds, notifications, badges or title changes, and no forbidden words', () => {
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  const html = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/index.html'), 'utf8');
  const i = js.indexOf('let partnersKey'), j = js.indexOf('function renderPlay', i);
  assert.ok(i >= 0 && j > i);
  const render = js.slice(i, j);
  for (const banned of [/\bapi\./, /\bfetch\(/, /setInterval|setTimeout/, /Notification|Audio|\.play\(|vibrate/, /document\.title|setAppBadge|favicon/, /innerHTML|insertAdjacentHTML|outerHTML/]) {
    assert.doesNotMatch(render, banned);
  }
  // The only request it can make is the existing Use action, through the Play there button.
  assert.match(render, /serverButton\('Play there', feed, useServer\)/);
  const words = /partner|federat|official|community server|centrali[sz]ed|cloud profile/i;
  const literals = render.match(/'(?:[^'\\]|\\.)*'/g) || [];
  for (const literal of literals) assert.doesNotMatch(literal, words);
  const block = html.slice(html.indexOf('id="watched-servers"'), html.indexOf('id="servers-panel"'));
  assert.ok(block.length > 0);
  assert.doesNotMatch(block, words);
  assert.doesNotMatch(html.slice(html.indexOf('id="games-form"'), html.indexOf('id="games-line-box"')), words);
});

test('a poll that changes room ages keeps focus on the same Play there button or Members summary', () => {
  const h = watchedServersHarness([watchedFeed(), watchedFeed({name: 'Second', status_url: 'https://other.example.org'})], {title: 'NPWR00001_00'});
  h.tagged('button')[1].focus();
  h.state.partners[0].rooms[0].age = '42s'; h.state.partners[1].rooms[0].age = '42s';
  h.render();
  assert.ok(h.all().includes(h.doc.activeElement), 'focus moved off the list');
  assert.equal(h.doc.activeElement, h.tagged('button')[1]);
  h.tagged('summary')[1].focus();
  h.state.partners[1].rooms[0].age = '72s';
  h.render();
  assert.equal(h.doc.activeElement, h.tagged('summary')[1]);
  // Focus that is not in the list is left alone.
  h.doc.activeElement = null;
  h.state.partners[1].rooms[0].age = '99s';
  h.render();
  assert.equal(h.doc.activeElement, null);
});

test('title IDs match without regard to letter case', () => {
  const h = watchedServersHarness([watchedFeed({rooms: [watchedRoom({title: 'NPWR00001_00'})]})], {games: [{title_id: 'npwr00001_00', name: 'Mine'}]});
  assert.deepEqual(h.tagged('button').map(n => n.textContent), ['Play there']);
  assert.ok(h.tagged('span').some(n => n.textContent === 'Mine'));
  const typed = watchedServersHarness([watchedFeed({rooms: [watchedRoom({title: 'npwr00001_00'})]})], {title: 'Npwr00001_00'});
  assert.equal(typed.tagged('button').length, 1);
});

test('a matching room with no players gives no hint', () => {
  const h = watchedServersHarness([watchedFeed({rooms: [watchedRoom({current: 0, members: []})]})], {title: 'NPWR00001_00'});
  assert.equal(h.tagged('button').length, 0);
  assert.equal(h.all().some(n => n.textContent.startsWith('Also ')), false);
  assert.ok(h.all().some(n => n.textContent === '0 of 4 players'));
  // Rooms without players do not add to the count of rooms that have them.
  const mixed = watchedServersHarness([watchedFeed({rooms: [watchedRoom({current: 0, members: []}), watchedRoom({id: 2, current: 3})]})], {title: 'NPWR00001_00'});
  assert.ok(mixed.all().some(n => n.textContent === 'Also 3 players on Friends.'));
});

test('the server that already is the Play target gets no hint, and each Play there names its server', () => {
  const feed = watchedFeed(), other = watchedFeed({name: 'Second', status_url: 'https://other.example.org'});
  const h = watchedServersHarness([feed, other], {title: 'NPWR00001_00', settings: {server: feed.server, status_url: feed.status_url}});
  assert.deepEqual(h.tagged('button').map(n => n.attributes['aria-label']), ['Play there: Second']);
  assert.deepEqual(h.all().filter(n => n.textContent.startsWith('Also ')).map(n => n.textContent), ['Also 2 players on Second.']);
  h.state.settings = {server: 'elsewhere.example.org:36100', status_url: ''};
  h.render();
  assert.deepEqual(h.tagged('button').map(n => n.attributes['aria-label']), ['Play there: Friends', 'Play there: Second']);
});
test('buildWords shows the first 8 characters of a room compatibility key, and nothing without one', () => {
  assert.equal(ui.buildWords('0123456789abcdef'), ' · build 01234567');
  assert.equal(ui.buildWords('b7'), ' · build b7');
  assert.equal(ui.buildWords(''), '');
  assert.equal(ui.buildWords(undefined), '');
  assert.equal(ui.buildWords(42), '');
});

test('the server notice banner shows the text and the stop time, and nothing without a notice', () => {
  const now = Date.UTC(2026, 0, 1, 12, 0, 0);
  assert.equal(ui.noticeLine(null, now), '');
  assert.equal(ui.noticeLine({text: ''}, now), '');
  assert.equal(ui.noticeLine({text: 7}, now), '');
  assert.equal(ui.noticeLine({text: 'Maintenance tonight', stops_at: 0}, now), 'Message from the server: Maintenance tonight');
  const soon = ui.noticeLine({text: 'Server restarting in 5 minutes for an update', stops_at: now + 300000}, now);
  assert.match(soon, /^Message from the server: Server restarting in 5 minutes for an update \(stopping about .+\)$/);
  assert.equal(ui.noticeLine({text: 'Restarting', stops_at: now - 1}, now), 'Message from the server: Restarting (its stop time has passed)');
});

test('the launch exchange hands a checked add-server offer to the page and nothing else', async () => {
  const capture = {bootstrap: nonce, token: ''}, offers = [];
  const add = {server: 'play.example.org:36100', name: 'Friends'};
  assert.equal(await ui.openSession(capture, storage(), async () => json({token, add}), o => offers.push(o)), token);
  assert.deepEqual(offers, [{server: 'play.example.org:36100', name: 'Friends'}]);
  for (const bad of [{server: 'play.example.org', name: ''}, {server: 'play.example.org:0', name: ''}, {server: 'play.example.org:70000', name: ''}, {server: 'user@play.example.org:1', name: ''}, {server: 'play.example.org/x:1', name: ''}, {server: 'play.example.org:1', name: 'a‮b'}, {server: 'play.example.org:1', name: 'x'.repeat(65)}, {server: 'play.example.org:1'}, 'play.example.org:1', null]) {
    assert.equal(await ui.openSession(capture, storage(), async () => json({token, add: bad}), o => offers.push(o)), token);
  }
  assert.equal(offers.length, 1, 'a malformed offer reached the page');
  // A refused link reaches the page only as a flag, and wins over any offer in the same reply.
  const notes = [];
  assert.equal(await ui.openSession(capture, storage(), async () => json({token, link_refused: true, add}), o => notes.push(o)), token);
  assert.deepEqual(notes, [{refused: true}]);
  assert.match(ui.LINK_REFUSED, /refused.*Nothing was saved, and no server named in the link was contacted/);
  assert.equal(await ui.openSession(capture, storage(), async () => json({token, add})), token, 'an offer without a handler is dropped');
});
test('addOfferFields uses the host as the name when the link has none', () => {
  assert.deepEqual(ui.addOfferFields({server: 'play.example.org:36100', name: ''}), {server: 'play.example.org:36100', name: 'play.example.org'});
  assert.deepEqual(ui.addOfferFields({server: '[2001:db8::1]:36100', name: ' '}), {server: '[2001:db8::1]:36100', name: '2001:db8::1'});
  assert.deepEqual(ui.addOfferFields({server: '192.0.2.1:1', name: 'LAN'}), {server: '192.0.2.1:1', name: 'LAN'});
  const astral = '\u{1F3AE}'.repeat(64); // 64 characters, 128 UTF-16 units: the app accepts it, so the page must too.
  assert.deepEqual(ui.addOfferFields({server: '192.0.2.1:1', name: astral}), {server: '192.0.2.1:1', name: astral});
  assert.equal(ui.addOfferFields({server: '192.0.2.1:1', name: astral + '\u{1F3AE}'}), null);
  // The same characters the app refuses: zero-width, bidi, byte order mark, Arabic letter mark, tab, line break, other spaces.
  for (const bad of ['a\u200bb', 'a\u202eb', 'a\ufeffb', 'a\u061cb', 'a\tb', 'a\nb', 'a\u00a0b', 'a\u3000b', 'a\u2028b']) assert.equal(ui.addOfferFields({server: '192.0.2.1:1', name: bad}), null, JSON.stringify(bad));
  assert.deepEqual(ui.addOfferFields({server: '192.0.2.1:1', name: 'Café über ネット'}), {server: '192.0.2.1:1', name: 'Café über ネット'});
  assert.match(ui.addOfferNote({server: 'play.example.org:36100'}), /Nothing was saved, and the link's server was not contacted.*press Add server/);
  assert.match(ui.addOfferElsewhere({server: 'play.example.org:36100'}), /Play page.*Nothing was saved, and the link's server was not contacted/);
});
// Since 0.14.0 the app may contact the player's own watched or saved servers while a link note is shown, so no link note
// may say that nothing was contacted; each names the link's server (or the server Use filled in) instead.
test('link notes say the link\'s server was not contacted, never that nothing was', () => {
  const add = {server: 'play.example.org:36100'}, join = {server: 'play.example.org:36100', title: 'NPWR00860_00', room: '42'};
  const notes = [ui.addOfferNote(add), ui.addOfferElsewhere(add), ui.LINK_REFUSED, ui.joinOfferNote(join, null), ui.joinOfferNote(join, {name: 'Friends'}), ui.joinOfferElsewhere(join)];
  for (const note of notes) {
    assert.doesNotMatch(note, /saved or contacted|Nothing (?:was |is )?contacted/, note);
    assert.match(note, /the link's server was not contacted|no server named in the link was contacted|nothing (?:has )?contacted the link's server/, note);
  }
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  assert.doesNotMatch(js, /saved or contacted/);
});
// applyAddOffer runs after app.js's browser-only early return, so the test cuts it out and runs it against a small fake DOM.
function addOfferHarness(mode) {
  const src = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  const reset = src.match(/  function resetServerForm\(\) \{[\s\S]*?\n  \}\n/), apply = src.match(/  function applyAddOffer\(fields\) \{[\s\S]*?\n  \}\n/);
  assert.ok(reset && apply, 'add-offer block not found');
  const els = {}, calls = [];
  const $ = id => els[id] || (els[id] = {id, value: 'typed', checked: true, hidden: true, textContent: '', focused: false, focus() {calls.push('focus:' + id);}, reset() {calls.push('reset:' + id); this.value = '';}});
  const text = (id, value) => { $(id).textContent = value; }, show = (id, visible) => { $(id).hidden = !visible; };
  const trap = new Proxy({}, {get: () => () => {calls.push('api'); throw new Error('request made');}});
  const body = 'let editingServer = {server: "old:1"}, setupLeft = false;\n' + reset[0] + apply[0] + '\nreturn {applyAddOffer, setupLeft: () => setupLeft, editing: () => editingServer};';
  const run = new Function('$', 'text', 'show', 'state', 'personal', 'addOfferNote', 'addOfferElsewhere', 'render', 'navigate', 'message', 'api', 'fetch', body)(
    $, text, show, {settings: {mode}}, ui.personal, ui.addOfferNote, ui.addOfferElsewhere, () => calls.push('render'), (page, focus) => calls.push('navigate:' + page + ':' + focus), value => calls.push('message:' + value), trap, () => calls.push('fetch'));
  return {els, calls, run, $};
}
test('an add-server link fills in the Add server form, focuses it, and saves or contacts nothing', () => {
  const h = addOfferHarness('play');
  h.run.applyAddOffer({server: 'play.example.org:36100', name: 'Friends'});
  assert.equal(h.$('server-name').value, 'Friends'); assert.equal(h.$('server-address').value, 'play.example.org:36100');
  assert.equal(h.$('server-status-url').value, ''); assert.equal(h.$('server-watch-rooms').checked, false);
  assert.equal(h.$('server-save').textContent, 'Add server'); assert.equal(h.$('server-edit-cancel').hidden, false);
  assert.equal(h.$('servers-link-note').hidden, false); assert.match(h.$('servers-link-note').textContent, /play\.example\.org:36100.*Nothing was saved/);
  assert.equal(h.run.editing(), null, 'an edit in progress became the target of the link');
  assert.equal(h.run.setupLeft(), true);
  assert.deepEqual(h.calls, ['render', 'navigate:play:false', 'reset:servers-form', 'focus:server-name']);
});
test('an add-server link in a host-only workspace only says where Saved servers are', () => {
  const h = addOfferHarness('host');
  h.run.applyAddOffer({server: 'play.example.org:36100', name: 'Friends'});
  assert.equal(h.calls.length, 1); assert.match(h.calls[0], /^message:.*Play page/);
  assert.equal(h.$('server-address').value, 'typed');
});
test('the link note sits in the Saved servers form panel as a hidden status', () => {
  const html = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/index.html'), 'utf8');
  assert.match(html, /<p class="callout" id="servers-link-note" role="status" aria-live="polite" hidden><\/p>/);
  assert.ok(html.indexOf('id="servers-link-note"') < html.indexOf('id="servers-form"'));
});
test('the launch exchange hands a checked join request to the page and nothing else', async () => {
  const capture = {bootstrap: nonce, token: ''}, joins = [], adds = [];
  const join = {server: 'play.example.org:36100', title: 'NPWR00860_00', room: '42'};
  assert.equal(await ui.openSession(capture, storage(), async () => json({token, join}), o => adds.push(o), j => joins.push(j)), token);
  assert.deepEqual(joins, [join]); assert.deepEqual(adds, []);
  for (const bad of [
    {server: 'play.example.org', title: 'T', room: '1'}, {server: 'play.example.org:0', title: 'T', room: '1'}, {server: 'user@play.example.org:1', title: 'T', room: '1'},
    {server: 'play.example.org:1', title: 't', room: '1'}, {server: 'play.example.org:1', title: 'A'.repeat(13), room: '1'}, {server: 'play.example.org:1', title: '', room: '1'},
    {server: 'play.example.org:1', title: '<b>', room: '1'}, {server: 'play.example.org:1', title: 'T', room: '0'}, {server: 'play.example.org:1', title: 'T', room: '01'},
    {server: 'play.example.org:1', title: 'T', room: '18446744073709551616'}, {server: 'play.example.org:1', title: 'T', room: '9'.repeat(21)}, {server: 'play.example.org:1', title: 'T', room: 7},
    {server: 'play.example.org:1', title: 'T', room: '1;x'}, {server: 'play.example.org:1', title: 'T'}, 'play.example.org:1', null]) {
    assert.equal(await ui.openSession(capture, storage(), async () => json({token, join: bad}), o => adds.push(o), j => joins.push(j)), token);
  }
  assert.equal(joins.length, 1, 'a malformed join request reached the page');
  // The app never sends both; if it did, the add offer alone is used.
  await ui.openSession(capture, storage(), async () => json({token, join, add: {server: 'play.example.org:36100', name: ''}}), o => adds.push(o), j => joins.push(j));
  assert.equal(adds.length, 1); assert.equal(joins.length, 1);
  assert.equal(await ui.openSession(capture, storage(), async () => json({token, join})), token, 'a join request without a handler is dropped');
  // A refused link is only a flag and wins over a join request in the same reply; the note names no action.
  const notes = [];
  await ui.openSession(capture, storage(), async () => json({token, join, link_refused: true}), o => notes.push(o), j => joins.push(j));
  assert.deepEqual(notes, [{refused: true}]); assert.equal(joins.length, 1);
  assert.match(ui.LINK_REFUSED, /not a valid re-psn:\/\/ link.*Nothing was saved, and no server named in the link was contacted/);
  assert.doesNotMatch(ui.LINK_REFUSED, /re-psn:\/\/add/);
});
test('joinOfferFields takes the largest room ID and the notes say nothing was saved and no game is started', () => {
  const max = {server: '[2001:db8::1]:65535', title: 'A-B_C', room: '18446744073709551615'};
  assert.deepEqual(ui.joinOfferFields(max), max);
  // The server is checked as strictly as the app's Go check: the same names and addresses pass, odd forms do not.
  for (const server of ['localhost:1', '192.0.2.1:36100', '0.example.org:1', '1.2.example.org:1', '0xbox.example.org:1', '99999999999999999999.example.org:1', 'a-b.c1.example:1', '08.example.org:1'])
    assert.ok(ui.joinOfferFields({server, title: 'T', room: '1'}), server);
  for (const server of ['play..example.org:1', '-play.example.org:1', 'play-.example.org:1', 'play.1example:1', '127.1:1', '010.0.0.1:1', '256.0.0.1:1', '2130706433:1', '0x7f000001:1', '0x1f.example.org:1', '017.example.org:1', '0b1.example.org:1', '0o17.example.org:1', '[192.0.2.1]:1', 'a'.repeat(64) + '.example:1'])
    assert.equal(ui.joinOfferFields({server, title: 'T', room: '1'}), null, server);
  const fields = {server: 'play.example.org:36100', title: 'NPWR00860_00', room: '42'};
  assert.match(ui.joinOfferNote(fields, null), /room 42 of title NPWR00860_00 on play\.example\.org:36100, which is not in your saved servers.*No server or setting was saved, and nothing (?:has )?contacted the link's server.*Save & check server.*Fill in Add server/);
  assert.match(ui.joinOfferNote(fields, {name: 'Friends'}), /your saved server Friends \(play\.example\.org:36100\).*No server or setting was saved, and nothing (?:has )?contacted the link's server/);
  assert.doesNotMatch(ui.joinOfferNote(fields, {name: 'Friends'}, true), /No server or setting was saved/);
  assert.match(ui.joinOfferNote(fields, {name: 'Friends'}, true, true), /It is your Play target now/);
  assert.doesNotMatch(ui.joinOfferNote(fields, {name: 'Friends'}), /Add server/);
  assert.match(ui.joinLaunchNote(fields, null), /starts a game only when you press Play.*Start the game for NPWR00860_00 yourself.*room 42/);
  assert.match(ui.joinLaunchNote(fields, {name: 'Racer'}), /Your game Racer.*press Use on it under Games.*room 42/);
  assert.match(ui.joinLaunchNote(fields, {name: 'Racer'}, true), /Press Play to start the chosen game.*PSNR_ROOM joins room 42/);
  assert.match(ui.joinOfferElsewhere(fields), /room 42.*Play page.*No server or setting was saved, and nothing (?:has )?contacted the link's server/);
});
// applyJoinOffer and renderJoin run after app.js's browser-only early return, so the test cuts their block out and runs it
// against a small fake DOM. state is the test's own object, so a test can change it as a state refresh would.
function joinOfferHarness(mode, servers = [], gamesList = []) {
  const src = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  const start = src.indexOf('  // The room to show is kept apart'), end = src.indexOf('  function serverStatus(c)');
  assert.ok(start > 0 && end > start, 'join-offer block not found');
  const els = {}, calls = [];
  const $ = id => els[id] || (els[id] = {id, value: 'typed', checked: true, hidden: true, open: false, textContent: '', focus() {calls.push('focus:' + id);}});
  const text = (id, value) => { $(id).textContent = value; }, show = (id, visible) => { $(id).hidden = !visible; };
  const trap = new Proxy({}, {get: () => () => {calls.push('api'); throw new Error('request made');}});
  const state = {settings: {mode, server: 'saved.example.org:36100', status_url: 'https://saved.example.org/status'}, games: {entries: gamesList}, servers: {entries: servers}};
  const check = src.match(/  const playCheck = async \(\) => \{[^\n]*\};\n/);
  assert.ok(check, 'playCheck not found');
  const body = 'let setupLeft = false, playDirty = false;\n' + src.slice(start, end) + check[0] + '\nreturn {applyJoinOffer, renderJoin, clearLinkedRoom, dismissJoin, playCheck, setupLeft: () => setupLeft, playDirty: () => playDirty, setDirty: v => { playDirty = v; }, joinOffer: () => joinOffer, linkedRoom: () => linkedRoom};';
  const sent = [];
  const saveSettings = async next => { sent.push(['settings', {server: next.server, status_url: next.status_url}]); return null; };
  const run = new Function('$', 'text', 'show', 'state', 'personal', 'joinOfferNote', 'joinLaunchNote', 'joinOfferElsewhere', 'savedServers', 'syncPicked', 'renderRooms', 'renderPartners', 'controls', 'render', 'navigate', 'message', 'api', 'fetch', 'saveSettings', 'joinPlayGames', 'renderJoinPlay', body)(
    $, text, show, state, ui.personal, ui.joinOfferNote, ui.joinLaunchNote, ui.joinOfferElsewhere, () => state.servers, () => calls.push('sync'), () => calls.push('rooms'), () => calls.push('partners'), () => calls.push('controls'),
    () => calls.push('render'), (page, focus) => calls.push('navigate:' + page + ':' + focus), value => calls.push('message:' + value), trap, () => calls.push('fetch'), saveSettings, ui.joinPlayGames, () => {});
  return {els, calls, run, $, state, sent};
}
const joinFields = {server: 'play.example.org:36100', title: 'NPWR00860_00', room: '42'};
test('a join link for an unsaved server preselects Play, offers Add server, and saves or contacts nothing', () => {
  const h = joinOfferHarness('play');
  h.run.applyJoinOffer(joinFields);
  assert.equal(h.$('play-server').value, 'play.example.org:36100'); assert.equal(h.$('play-status-url').value, '');
  assert.equal(h.$('play-title-id').value, 'NPWR00860_00'); assert.equal(h.$('play-filters').open, true);
  assert.equal(h.$('rooms-filter-text').value, 'typed', 'the typed rooms filter is left alone'); assert.equal(h.run.linkedRoom(), '42');
  assert.equal(h.$('play-join-room').value, '42'); assert.equal(h.$('play-join').hidden, false); assert.equal(h.$('play-join-add').hidden, false);
  assert.match(h.$('play-join-note').textContent, /not in your saved servers.*No server or setting was saved, and nothing (?:has )?contacted the link's server/);
  assert.match(h.$('play-join-launch').textContent, /starts a game only when you press Play/);
  assert.equal(h.run.playDirty(), true, 'the filled-in boxes must count as unsaved edits'); assert.equal(h.run.setupLeft(), true);
  assert.deepEqual(h.run.joinOffer(), joinFields);
  assert.deepEqual(h.calls, ['render', 'navigate:play:false', 'sync', 'rooms', 'partners', 'controls', 'focus:play-join-title']);
});
test('a join link for a saved server uses its status URL and points at a matching game', () => {
  const h = joinOfferHarness('both', [{name: 'Other', server: 'other.example.org:36100'}, {name: 'Friends', server: 'play.example.org:36100', status_url: 'https://play.example.org/status'}],
    [{name: 'Elsewhere', server: 'other.example.org:36100', title_id: 'NPWR00860_00'}, {name: 'Racer', server: 'play.example.org:36100', title_id: 'NPWR00860_00'}]);
  h.run.applyJoinOffer(joinFields);
  assert.equal(h.$('play-status-url').value, 'https://play.example.org/status'); assert.equal(h.$('play-join-add').hidden, true);
  assert.match(h.$('play-join-note').textContent, /your saved server Friends.*No server or setting was saved, and nothing (?:has )?contacted the link's server/); assert.match(h.$('play-join-launch').textContent, /Your game Racer/);
  assert.ok(!h.calls.includes('api') && !h.calls.includes('fetch'));
});
test('the join panel follows the state: Add server and Save & check end the nothing-saved note', () => {
  const h = joinOfferHarness('play');
  h.run.applyJoinOffer(joinFields);
  // The person adds the server through Fill in Add server: the next refresh shows it as saved, without the Add step.
  h.state.servers = {entries: [{name: 'Friends', server: 'play.example.org:36100'}]}; h.run.renderJoin();
  assert.equal(h.$('play-join-add').hidden, true);
  assert.match(h.$('play-join-note').textContent, /your saved server Friends/); assert.doesNotMatch(h.$('play-join-note').textContent, /No server or setting was saved|not in your saved servers/);
  // Then Save & check server: the Play boxes are saved and this server is the target.
  h.run.setDirty(false); h.state.settings.server = 'play.example.org:36100'; h.run.renderJoin();
  assert.match(h.$('play-join-note').textContent, /It is your Play target now/); assert.doesNotMatch(h.$('play-join-note').textContent, /No server or setting was saved/);
  // Saving the target alone, with the server still unsaved, also ends the note but keeps Fill in Add server.
  const u = joinOfferHarness('play');
  u.run.applyJoinOffer(joinFields); u.run.setDirty(false); u.state.settings.server = 'play.example.org:36100'; u.run.renderJoin();
  assert.match(u.$('play-join-note').textContent, /It is your Play target now/); assert.doesNotMatch(u.$('play-join-note').textContent, /No server or setting was saved/);
  assert.equal(u.$('play-join-add').hidden, false);
});
test('a link-set room matches one room ID exactly, and Show all rooms, Dismiss and a new link clear or replace it', () => {
  const rooms = [{id: '8', title: 'NPWR00860_00', current: 1, max: 4}, {id: '86', title: 'SYNTHETIC', current: 1, max: 4}, {id: '12', title: 'TITLE8', current: 1, max: 4}, {id: '18', title: 'T', current: 1, max: 4}];
  assert.deepEqual(ui.filterRooms(rooms, '', false, '8').map(r => r.id), ['8']);
  assert.deepEqual(ui.filterRooms(rooms, '8', false).map(r => r.id), ['8', '86', '12', '18'], 'the typed filter keeps matching any part');
  assert.deepEqual(ui.filterRooms(rooms, '', false, '').map(r => r.id), ['8', '86', '12', '18']);
  assert.deepEqual(ui.filterRooms([{id: '8', current: 4, max: 4}], '', true, '8'), [], 'the free-slots box still applies');
  assert.match(ui.linkedRoomWords('8'), /^Showing room 8 from a link\./);
  const h = joinOfferHarness('play');
  h.run.applyJoinOffer({...joinFields, room: '8'}); assert.equal(h.run.linkedRoom(), '8');
  h.run.clearLinkedRoom(); assert.equal(h.run.linkedRoom(), ''); assert.equal(h.$('play-join').hidden, false, 'Show all rooms keeps the panel');
  h.run.applyJoinOffer({...joinFields, room: '9'}); assert.equal(h.run.linkedRoom(), '9');
  h.run.applyJoinOffer({...joinFields, room: '10'}); assert.equal(h.run.linkedRoom(), '10', 'a new link replaces the room');
  h.run.dismissJoin(); assert.equal(h.run.linkedRoom(), ''); assert.equal(h.run.joinOffer(), null); assert.equal(h.$('play-join').hidden, true);
  const html = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/index.html'), 'utf8');
  assert.match(html, /<div class="actions" id="rooms-linked" hidden><span class="tag" id="rooms-linked-note" role="status"><\/span><button type="button" id="rooms-linked-clear">Show all rooms<\/button><\/div>/);
});
test('the connection doctor waits while the Play boxes hold unsaved edits', () => {
  assert.equal(ui.doctorGate(false), '');
  assert.equal(ui.doctorGate(true), 'Save & check the server first; the doctor checks the saved game server.');
  const src = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  assert.match(src, /\$\('doctor-run'\)\.disabled = blocked \|\| !state\.settings\.server \|\| playDirty;/);
  assert.match(src, /\$\('doctor-run'\)\.addEventListener\('click', \(\) => \{ if \(doctorRunning \|\| !state \|\| !state\.settings\.server \|\| playDirty\) return;/);
  const html = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/index.html'), 'utf8');
  assert.match(html, /<p class="muted" id="doctor-dirty" hidden><\/p>/);
});
test('a join link in a host-only workspace only says where to join from', () => {
  const h = joinOfferHarness('host');
  h.run.applyJoinOffer(joinFields);
  assert.equal(h.calls.length, 1); assert.match(h.calls[0], /^message:.*Play page/);
  assert.equal(h.$('play-server').value, 'typed'); assert.equal(h.$('play-join').hidden, true);
});
test('the join panel sits hidden above the Play form with a copy button for the room ID', () => {
  const html = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/index.html'), 'utf8');
  assert.match(html, /<div class="panel" id="play-join" aria-labelledby="play-join-title" hidden>/);
  assert.ok(html.indexOf('id="play-join"') < html.indexOf('id="play-form"'));
  for (const id of ['play-join-note', 'play-join-launch', 'play-join-room', 'play-join-copy', 'play-join-add', 'play-join-dismiss', 'play-join-copy-note', 'play-filters']) assert.ok(html.includes('id="' + id + '"'), id);
  assert.match(html, /<button type="button" id="play-join-add" hidden>Fill in Add server<\/button>/);
});

test('Dismiss puts the Play boxes back to the saved settings, so a later submit sends the saved server, not the link', async () => {
  const h = joinOfferHarness('play');
  h.$('play-title-id').value = 'OLDTITLE';
  h.run.applyJoinOffer(joinFields);
  h.run.applyJoinOffer({...joinFields, room: '7'}); // a second link keeps the title from before the first
  assert.equal(h.$('play-server').value, 'play.example.org:36100'); assert.equal(h.run.playDirty(), true);
  h.calls.length = 0;
  h.run.dismissJoin();
  assert.equal(h.$('play-server').value, 'saved.example.org:36100'); assert.equal(h.$('play-status-url').value, 'https://saved.example.org/status');
  assert.equal(h.$('play-title-id').value, 'OLDTITLE'); assert.equal(h.run.playDirty(), false);
  assert.equal(h.$('play-join').hidden, true); assert.equal(h.run.linkedRoom(), '');
  assert.ok(h.calls.includes('controls'), 'the controls are refreshed, which re-enables the doctor');
  assert.ok(!h.calls.includes('focus:play-server'), 'focus must not be left in the Game server box');
  assert.ok(h.calls.includes('focus:play-title'));
  await h.run.playCheck();
  assert.deepEqual(h.sent, [['settings', {server: 'saved.example.org:36100', status_url: 'https://saved.example.org/status'}]]);
  const src = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  assert.match(src, /\$\('play-join-dismiss'\)\.addEventListener\('click', dismissJoin\);/);
});
test('the link room waits for a check of the link server that finished after the link', () => {
  const offer = {server: 'play.example.org:36100'}, since = 1000;
  assert.equal(ui.linkedRoomState({address: 'play.example.org:36100', checked_at: 2000}, offer, '8', since), 'ready');
  assert.equal(ui.linkedRoomState({address: 'other.example.org:36100', checked_at: 2000}, offer, '8', since), 'pending', 'an earlier check of another server');
  assert.equal(ui.linkedRoomState({address: 'play.example.org:36100', checked_at: 500}, offer, '8', since), 'pending', 'a check from before the link');
  assert.equal(ui.linkedRoomState({status: 'unchecked'}, offer, '8', since), 'pending');
  assert.equal(ui.linkedRoomState({address: 'play.example.org:36100', checked_at: 2000}, offer, '', since), 'none');
  assert.equal(ui.linkedRoomState({address: 'play.example.org:36100', checked_at: 2000}, null, '8', since), 'none');
  assert.equal(ui.linkedRoomPendingWords('8'), 'Room 8 will be shown after Save & check server.');
  // renderRooms shows no rows and the waiting line while the state is pending.
  const src = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  assert.match(src, /const shown = pending \? \[\] : filterRooms\(all, text_, free, linkedRoom\)/);
});
// The shared hostile names (server/testdata/hostile_names.json), decoded as JSON delivers them: each invalid UTF-8 byte becomes
// U+FFFD, which the rule shows as one '?', as the byte itself would be.
const nameAttacks = JSON.parse(require('node:fs').readFileSync(require('node:path').join(__dirname, '../server/testdata/hostile_names.json'), 'utf8'))
  .names.map(n => [new TextDecoder().decode(Buffer.from(n.name_hex, 'hex')), n.shown]);
test('displayName shows every hostile name by the allow list', () => {
  for (const [name, shown] of nameAttacks) assert.equal(ui.displayName(name), shown, name);
});
test('memberLabels gives the display name and, apart from it, the mark or a valid tag', () => {
  assert.deepEqual(ui.memberLabels({members: ['Ratchet ✓, x', 'Clank', 'Qwark', 'Old'], tags: ['a3f9', 'ffff', 'A3F9', '<b>'], signed_in: [false, true, false, false]}),
    [{name: 'Ratchet????x', mark: '', tag: '·a3f9'}, {name: 'Clank', mark: '✓', tag: ''}, {name: 'Qwark', mark: '', tag: ''}, {name: 'Old', mark: '', tag: ''}]);
  assert.deepEqual(ui.memberLabels({members: ['One']}), [{name: 'One', mark: '', tag: ''}]);
});
// The members' text as drawn: the name element, then a mark or tag element of its own.
const drawnMembers = list => list.children.filter(n => n.className === 'member').map(m => m.children.map(n => [n.className, n.textContent]));
test('watched rooms show every hostile name by the rule, with the mark and tag as elements of their own', () => {
  const members = nameAttacks.map(([name]) => name);
  const h = watchedServersHarness([watchedFeed({rooms: [watchedRoom({max: 32, current: members.length, members, tags: members.map((_, i) => (0xa000 + i).toString(16)), signed_in: members.map((_, i) => i === 1)})]})]);
  const [details] = h.tagged('details');
  assert.deepEqual(drawnMembers(details.children[1]), nameAttacks.map(([, shown], i) =>
    [['member-name', shown], i === 1 ? ['member-mark', ' ✓'] : ['member-tag', ' ·' + (0xa000 + i).toString(16)]]));
  const names = h.all().filter(n => n.className === 'member-name').map(n => n.textContent);
  assert.ok(names.every(n => /^[A-Za-z0-9_?-]*$/.test(n)));
});
test('the Play rooms table and leaderboards draw names through the rule', () => {
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  assert.match(js, /r\.current \+ '\/' \+ r\.max, memberList\('span', r\)\]/);
  assert.match(js, /b\.leader \? displayName\(b\.leader\) : '—'/);
  assert.doesNotMatch(js, /members[^\n]*\.join\(', '\)/);
});
const colourDefaults = {
  dark: {background: '#101113', surface: '#161719', text: '#9f9e99', muted: '#7a837c', accent: '#a7d8b0', good: '#a7d8b0', warn: '#d9c27e', bad: '#ac7f7b'},
  light: {background: '#fbf1c7', surface: '#f4e8be', text: '#654735', muted: '#654735', accent: '#4f3829', good: '#2f6b2a', warn: '#7a4f00', bad: '#4f3829'}
};
test('colour contrast matches the status page and the Go mirror (config.TestContrast)', () => {
  const status = require('../server/status.js');
  for (const [a, b, want] of [['#000000', '#ffffff', 21], ['#777777', '#777777', 1], ['#777777', '#ffffff', 4.478], ['#767676', '#ffffff', 4.542], ['#7a837c', '#161719', 4.583]]) {
    assert.ok(Math.abs(ui.contrast(a, b) - want) < 0.001, a + ' on ' + b);
    assert.equal(ui.contrast(a, b), status.contrast(a, b));
  }
});
test('colour slots accept only #rrggbb and fall back to the default per slot', () => {
  assert.deepEqual(ui.COLOUR_SLOTS, ['background', 'surface', 'text', 'muted', 'accent', 'good', 'warn', 'bad']);
  for (const v of ['#000000', '#A7d8B0']) assert.equal(ui.validColour(v), true);
  for (const v of ['', '#fff', 'a7d8b0', '#a7d8b00', '#a7d8bg', ' #a7d8b0', 'red', null, 7]) assert.equal(ui.validColour(v), false);
  const set = ui.colourSet({background: '#ABCDEF', text: 'nope'}, colourDefaults.dark);
  assert.deepEqual(set, {...colourDefaults.dark, background: '#abcdef'});
});
test('the contrast warning is written in words for every pair below 4.5:1 and for bad values', () => {
  for (const mode of ['dark', 'light']) assert.deepEqual(ui.colourWarnings(colourDefaults[mode], colourDefaults[mode]), [], mode + ' defaults warn');
  const lines = ui.colourWarnings({...colourDefaults.dark, muted: '#333333', warn: '#zzzzzz'}, colourDefaults.dark);
  assert.deepEqual(lines, ['warn is not #rrggbb; the default #d9c27e is used.', 'muted on background is 1.4:1, below 4.5:1; it may be hard to read.', 'muted on surface is 1.4:1, below 4.5:1; it may be hard to read.']);
  // Rounded down, so a pair just under the limit never reads as 4.5:1.
  assert.match(ui.colourWarnings({...colourDefaults.light, background: '#ffffff', surface: '#ffffff', text: '#777777'}, colourDefaults.light).join('\n'), /text on background is 4\.4:1/);
});
test('custom colours set the page variables only when they differ from the preset', () => {
  assert.equal(ui.colourVars(colourDefaults.dark, colourDefaults.dark), null);
  assert.equal(ui.colourVars({}, colourDefaults.dark), null);
  assert.equal(ui.colourVars({...colourDefaults.light, text: 'bad'}, colourDefaults.light), null);
  const vars = ui.colourVars({...colourDefaults.dark, background: '#000000', text: '#ffffff'}, colourDefaults.dark);
  assert.deepEqual(vars, {'--page': '#000000', '--text': '#ffffff', '--strong': '#ffffff'});
  assert.deepEqual(ui.colourVars({...colourDefaults.dark, surface: '#202020'}, colourDefaults.dark), {'--panel': '#202020', '--hover': ui.mixColour('#202020', colourDefaults.dark.text, .12)});
  assert.equal(ui.mixColour('#000000', '#ffffff', .5), '#808080'); assert.equal(ui.mixColour('#123456', '#abcdef', 0), '#123456');
});
test('changing one colour slot leaves every other CSS variable at the preset', () => {
  // The preset's variables, from app.css: the page applies colourVars over them as inline values, so a variable left out
  // of colourVars keeps the stylesheet's own value (for example dark --alert #d19a94, light --alert #a12a1f).
  const css = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.css'), 'utf8');
  const all = [...new Set([...css.matchAll(/(--[a-z0-9]+)\s*:/g)].map(m => m[1]))];
  assert.ok(['--page', '--panel', '--hover', '--text', '--strong', '--frame', '--line', '--muted', '--detail', '--accent', '--good', '--warn', '--bad', '--alert'].every(v => all.includes(v)));
  for (const mode of ['dark', 'light']) for (const slot of ui.COLOUR_SLOTS) {
    const changed = ui.colourVars({...colourDefaults[mode], [slot]: '#010203'}, colourDefaults[mode]);
    assert.deepEqual(Object.keys(changed).sort(), [...ui.COLOUR_DERIVED[slot]].sort(), mode + ' ' + slot);
    for (const name of all) if (!ui.COLOUR_DERIVED[slot].includes(name)) assert.equal(changed[name], undefined, mode + ' ' + slot + ' changed ' + name);
  }
  assert.deepEqual(Object.values(ui.COLOUR_DERIVED).flat().sort(), ['--accent', '--alert', '--bad', '--detail', '--good', '--hover', '--muted', '--page', '--panel', '--strong', '--text', '--warn']);
});
test('colours export as small JSON and import back, with a default for each missing or bad slot', () => {
  const dark = {...colourDefaults.dark, accent: '#00FF00'}, text = ui.exportColours(dark, {}, colourDefaults);
  assert.ok(text.length < 1024);
  const back = ui.importColours(text, colourDefaults);
  assert.deepEqual(back.dark, {...colourDefaults.dark, accent: '#00ff00'}); assert.deepEqual(back.light, colourDefaults.light); assert.deepEqual(back.fellBack, []);
  const partial = ui.importColours(JSON.stringify({re_psn_colours: 1, dark: {background: '#000000', text: 'url(x)'}}), colourDefaults);
  assert.equal(partial.dark.background, '#000000'); assert.equal(partial.dark.text, colourDefaults.dark.text);
  assert.deepEqual(partial.fellBack, ['dark surface', 'dark text', 'dark muted', 'dark accent', 'dark good', 'dark warn', 'dark bad', 'all of light']);
  for (const bad of ['', 'not json', '[]', '{}', JSON.stringify({re_psn_colours: 2}), 'x'.repeat(5000)]) assert.throws(() => ui.importColours(bad, colourDefaults), /exported colours/);
});
test('the colours route is a fixed local POST', async () => {
  const calls = [], api = ui.makeAPI(token, async (url, options) => {calls.push([url, options]); return json({settings: {mode: 'play'}});});
  await api.post('/api/colours', {dark: {}, light: {}});
  assert.equal(calls[0][0], '/api/colours'); assert.equal(calls[0][1].method, 'POST');
  for (const other of ['/api/colours/', '/api/colours/import', '/api/colors']) await assert.rejects(api.post(other, {}), /Unsupported/);
});

test('Play sends the saved game by name with what the page shows, and checks what it can pass to a game', () => {
  const game = {name: 'Racer', program: '/games/racer', args: ['--fullscreen', 'a b'], launch_key: 'k1', title_id: 'NPWR00860_00', server: 'play.example.org:36100'};
  assert.deepEqual(ui.playBody(game, {server: 'play.example.org:36100', title: 'NPWR00860_00', room: ''}, false),
    {name: 'Racer', program: '/games/racer', launch_key: 'k1', server: 'play.example.org:36100', title: 'NPWR00860_00', room: '', link: false, confirm: ''});
  assert.deepEqual(ui.playBody(game, {server: 'f.example:1', title: 'NPWR00860_00', room: '42'}, true, '7-8'),
    {name: 'Racer', program: '/games/racer', launch_key: 'k1', server: 'f.example:1', title: 'NPWR00860_00', room: '42', link: true, confirm: '7-8'});
  assert.equal(ui.playStarts(game, {server: 'f.example:1', title: 'NPWR00860_00', room: '42'}),
    'Play starts /games/racer with the arguments [--fullscreen] [a b] and gives it PSNR_SERVER=f.example:1, PSNR_TITLE=NPWR00860_00, PSNR_ROOM=42.');
  assert.equal(ui.playStarts({program: '/g'}, {server: 'h:1', title: '', room: ''}), 'Play starts /g and gives it PSNR_SERVER=h:1.');
  for (const ok of ['1', '42', '4294967295']) assert.ok(ui.playRoom(ok), ok);
  for (const bad of ['0', '042', '4294967296', '-1', '1 ', '', undefined]) assert.equal(ui.playRoom(bad), false, String(bad));
  assert.ok(ui.playTitle('NPWR00860_00'));
  for (const bad of ['SYNTH', 'npwr00860_00', 'NPWR00860_000', '']) assert.equal(ui.playTitle(bad), false, bad);
  const fields = {server: 'f.example:1', title: 'NPWR00860_00', room: '42'};
  assert.deepEqual(ui.joinPlayGames(fields, [game, {...game, name: 'NoProgram', program: ''}, {...game, name: 'Other', title_id: 'NPWR11111_00'}, {...game, name: 'Second'}]).map(g => g.name), ['Racer', 'Second']);
  assert.match(ui.joinPlayProblem(fields, null), /only once you saved it/);
  assert.equal(ui.joinPlayProblem(fields, {name: 'Friend'}), '');
  assert.match(ui.joinPlayProblem({...fields, room: '4294967296'}, {name: 'Friend'}), /too large/);
  assert.match(ui.joinPlayProblem({...fields, title: 'SYNTH'}, {name: 'Friend'}), /not in the form/);
});
test('the join panel chooses the game last started for the title, keeps a choice already made, and falls back to the first', () => {
  const choices = [{name: 'Racer'}, {name: 'Second'}], title = 'NPWR00860_00';
  assert.equal(ui.joinPlayChoice(choices, '', {[title]: 'Second'}, title), 'Second');
  assert.equal(ui.joinPlayChoice(choices, 'Racer', {[title]: 'Second'}, title), 'Racer', 'a choice made in the panel stays');
  assert.equal(ui.joinPlayChoice(choices, 'Gone', {[title]: 'Second'}, title), 'Second');
  assert.equal(ui.joinPlayChoice(choices, '', {[title]: 'Removed'}, title), 'Racer', 'a stale record falls back to the first');
  assert.equal(ui.joinPlayChoice(choices, '', {NPWR11111_00: 'Second'}, title), 'Racer', 'another title\'s record does not count');
  for (const none of [undefined, null, {}, 'x']) assert.equal(ui.joinPlayChoice(choices, '', none, title), 'Racer');
  assert.equal(ui.joinPlayChoice([{name: 'A'}, {name: 'toString'}], '', {}, 'toString'), 'A', 'only own keys count');
});
test('the game form keeps arguments exactly as typed, drops empty boxes, and never sends a confirmation', () => {
  const body = ui.gameFormBody({name: ' G ', server: 'h:1', statusURL: '', player: '', title: 'npwr00860_00 ', program: ' /games/g ', args: [' spaced ', '', '$(x)']}, 'Old');
  assert.deepEqual(body, {name: 'G', server: 'h:1', status_url: '', player_name: '', title_id: 'npwr00860_00', program: '/games/g', args: [' spaced ', '$(x)'], allow_shared: false, replace: 'Old'});
  assert.equal('replace' in ui.gameFormBody({name: 'G', server: 'h:1', player: '', title: '', program: '', args: []}, null), false);
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  assert.doesNotMatch(js, /program_confirmed/);
});
test('the game form sends the option to allow a program others can change, only when its box is ticked', () => {
  const base = {name: 'G', server: 'h:1', player: '', title: '', program: '/mnt/games/g', args: []};
  assert.equal(ui.gameFormBody({...base, allowShared: true}, null).allow_shared, true);
  assert.equal(ui.gameFormBody({...base, allowShared: false}, null).allow_shared, false);
  assert.equal(ui.gameFormBody({...base, allowShared: 'on'}, null).allow_shared, false, 'only a real tick counts');
  assert.equal(ui.gameFormBody(base, null).allow_shared, false);
  const root = path.join(__dirname, '../app/internal/webui/assets'), html = fs.readFileSync(path.join(root, 'index.html'), 'utf8'), js = fs.readFileSync(path.join(root, 'app.js'), 'utf8');
  const go = fs.readFileSync(path.join(__dirname, '../app/internal/games/games.go'), 'utf8');
  // The box sits in the Games form, with the same words as the app's refusals and the page's warning.
  const form = html.slice(html.indexOf('<form id="games-form">'), html.indexOf('</form>', html.indexOf('<form id="games-form">')));
  assert.match(form, /<label class="checkbox"><input id="game-allow-shared" type="checkbox"[^>]*>Allow this program even though other users can change it or its folders<\/label>/);
  assert.match(form, /NTFS or exFAT/); assert.match(form, /group-writable home/); assert.match(form, /\/Applications/);
  assert.equal(ui.ALLOW_SHARED_OPTION, 'Allow this program even though other users can change it or its folders');
  assert.ok(go.includes('const AllowSharedOption = "' + ui.ALLOW_SHARED_OPTION + '"'), 'the app names the option in the same words');
  assert.match(js, /allowShared: \$\('game-allow-shared'\)\.checked\}, editingGame\)/);
  assert.match(js, /\$\('game-allow-shared'\)\.checked = e\.allow_shared === true;/);
  // Only the Games form sends it: no other request body names the field.
  assert.equal(js.split('allow_shared:').length - 1, 1);
});
test('the join panel Play waits about a second after a link is shown, and its click handler checks the wait too', () => {
  assert.equal(ui.joinPlayWait(1000, 1000), 1000);
  assert.equal(ui.joinPlayWait(1000, 1500), 500);
  assert.equal(ui.joinPlayWait(1000, 2000), 0);
  assert.equal(ui.joinPlayWait(1000, 5000), 0);
  assert.equal(ui.joinPlayWait(5000, 1000), 1000, 'a clock that went back still waits at most a second');
  const root = path.join(__dirname, '../app/internal/webui/assets'), html = fs.readFileSync(path.join(root, 'index.html'), 'utf8'), js = fs.readFileSync(path.join(root, 'app.js'), 'utf8');
  assert.match(html, /<button class="primary" type="button" id="play-join-play">Play<\/button>/);
  const handler = js.slice(js.indexOf("$('play-join-play').addEventListener"), js.indexOf("$('play-join-play').addEventListener") + 300);
  assert.match(handler, /if \(joinPlayWait\(joinAt, Date\.now\(\)\) > 0\) return null;/);
  assert.match(js, /button\.disabled = wait > 0;/);
});
test('the Play confirmation shows the full program path and every argument on its own line, as entered', () => {
  const text = ui.playConfirmText('Racer', '/games/racer', ['--fullscreen', 'a b', '$(id)', ' spaced ']);
  assert.match(text, /^Play starts \/games\/racer for Racer with these arguments, one per line, as entered:\n--fullscreen\na b\n\$\(id\)\n spaced \n\n/);
  assert.match(text, /asks again if the program path, the arguments or the option to allow a program others can change are changed, or if the file at that path is replaced or written to/);
  assert.match(text, /no protection against someone who holds this app's session token/);
  assert.match(ui.playConfirmText('Racer', '/games/racer', []), /^Play starts \/games\/racer for Racer with no arguments\./);
  assert.match(ui.playConfirmText('Racer', '/games/racer', undefined), /with no arguments\./);
  assert.doesNotMatch(ui.playConfirmText('R‮acer', '/g\u0007', ['a‮b']), /[\u0007‮]/);
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  assert.match(js, /confirm\('Start this program\?', playConfirmText\(e\.name, next\.program, next\.args, next\.allow_shared === true\), 'Start it'\)/);
  assert.doesNotMatch(text, /other users/i);
});
test('the Play confirmation says other users could change the program when the game allows that', () => {
  // The warning comes before the arguments, and the dialog does not promise to notice a replaced file.
  const text = ui.playConfirmText('Racer', '/mnt/shared/racer', ['a b', ' x'], true);
  assert.match(text, /^Play starts \/mnt\/shared\/racer for Racer\.\n\nOther users of this computer may be able to change this program or a folder it is in, and so what it runs: this game allows that \(Allow this program even though other users can change it or its folders\)\.\n\nIts arguments, one per line, as entered:\na b\n x\n\nThe app asks again if the program path, the arguments or that option change\./);
  assert.match(text, /cannot promise to notice a replaced file: another user could swap it just before it starts/);
  assert.doesNotMatch(text, /replaced or written to/);
  assert.match(ui.playConfirmText('Racer', '/mnt/shared/racer', [], true), /\n\nIt has no arguments\.\n\n/);
  assert.doesNotMatch(ui.playConfirmText('Racer', '/mnt/shared/racer', [], false), /Other users/);
  // The games table says the same, in the same hedged words.
  const js = fs.readFileSync(path.join(__dirname, '../app/internal/webui/assets/app.js'), 'utf8');
  assert.match(js, /e\.allow_shared \? ' \(other users may be able to change it\)'/);
});
test('the confirm dialog keeps spaces as entered, and no dialog text starts a line with spaces from code indentation', () => {
  const root = path.join(__dirname, '../app/internal/webui/assets'), css = fs.readFileSync(path.join(root, 'app.css'), 'utf8'), js = fs.readFileSync(path.join(root, 'app.js'), 'utf8'), html = fs.readFileSync(path.join(root, 'index.html'), 'utf8');
  assert.match(css, /#confirm-description\{white-space:pre-wrap;/);
  assert.doesNotMatch(css, /#confirm-description\{[^}]*pre-line/);
  assert.match(html, /<p id="confirm-description"><\/p>/, 'the dialog text is set only from script');
  // Every description is built from quoted strings, never a template literal that could carry indentation.
  for (const m of js.matchAll(/await confirm\(/g)) assert.doesNotMatch(js.slice(m.index, js.indexOf(')', m.index + 15) + 1), /`/);
  for (const t of [ui.playConfirmText('A', '/g', ['x'], true), ui.playConfirmText('A', '/g', [], false)]) assert.doesNotMatch(t, /^[ \t]|\n[ \t]/);
});
