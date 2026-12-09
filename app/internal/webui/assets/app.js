/* Private local UI. Backend authority stays in Go; no external resources. */
(() => {
  'use strict';
  const MAX_ARCHIVE = 4 * 1024 * 1024 + 52;
  const MAX_JSON = 8 * 1024 * 1024;
  // Check all runs 4 servers at a time with 5 s each; 64 unreachable ones take 80 s.
  const CHECK_ALL_MS = 100000;
  const SESSION_KEY = 're-psn-ui-token-v1';
  const ROUTES = new Set(['/api/settings', '/api/play', '/api/host/start', '/api/host/stop', '/api/host/invite', '/api/host/status', '/api/lan/find', '/api/doctor', '/api/profile/create', '/api/catalog', '/api/grant', '/api/revoke', '/api/friends', '/api/profile/export', '/api/profile/restore', '/api/shutdown', '/api/servers/add', '/api/servers/remove', '/api/servers/check', '/api/servers/check-all', '/api/servers/use', '/api/servers/export', '/api/servers/preview', '/api/servers/import', '/api/servers/clear-history', '/api/games/add', '/api/games/remove', '/api/games/use', '/api/colours', '/api/games/play']);
  const personal = mode => mode === 'play' || mode === 'both';
  const hosting = mode => mode === 'host' || mode === 'both';
  function readGuard() { let generation = 0; return {capture: () => generation, invalidate: () => {generation++;}, current: value => value === generation}; }
  // Text from the app, shown as text: control and text-direction characters, line and paragraph separators and the
  // invisible characters the app refuses in a program path or argument (U+00AD, U+034F, U+180E, U+200B-U+200D,
  // U+2060-U+2064, U+FEFF and the variation selectors) are dropped, so nothing shown hides or reorders a character.
  const clean = value => String(value == null ? '' : value).replace(/[\u0000-\u0008\u000b-\u001f\u007f-\u009f\u00ad\u034f\u180e\u200b-\u200d\u202a-\u202e\u2028\u2029\u2060-\u2064\u2066-\u2069\ufe00-\ufe0f\ufeff]|\udb40[\udd00-\uddef]/g, '').slice(0, 8192);
  function fragmentToken(hash) {
    const match = /^#token=([a-f0-9]{64})$/.exec(hash || '');
    if (!match) throw new Error('Open the private launch link from the running app.');
    return match[1];
  }
  // The re-psn window gives its page a window key before this script runs (as a read-only property of the window object);
  // a browser tab has none. The key is sent with every request and never stored, shown or put in a link. When the window
  // started the app, the app takes actions only with it.
  const WINDOW_HEADER = 'X-Re-Psn-Window';
  function windowKeyOf(scope) {
    try { const key = scope ? scope.__rePsnWindowKey : ''; return typeof key === 'string' && /^[a-f0-9]{64}$/.test(key) ? key : ''; } catch { return ''; }
  }
  const WINDOW_ONLY_NOTE = 'The re-psn window started this app, so changes are made only in that window: this browser tab can look but not change anything. To use a browser tab instead, close the window and start the app with re-psn-app ui --browser.';
  // The note for a page without a window key when the app takes actions only from its window, or ''.
  function windowOnlyNote(state, windowKey) { return state && state.window_only === true && !windowKey ? WINDOW_ONLY_NOTE : ''; }
  function storageHandle(storage) { try { return typeof storage === 'function' ? storage() : storage; } catch { return null; } }
  function takeToken(location, history, storage) {
    const fragment = location.hash;
    // Strip secrets before reading storage, rendering or making any request.
    history.replaceState(null, '', location.pathname);
    storage = storageHandle(storage);
    if (fragment) {
      let token;
      try { token = fragmentToken(fragment); }
      catch (error) { try { storage.removeItem(SESSION_KEY); } catch {} throw error; }
      // The URI carries only a one-use bootstrap, never the lasting API key.
      try { storage.removeItem(SESSION_KEY); } catch {}
      return {bootstrap: token, token: ''};
    }
    let saved;
    try { saved = storage.getItem(SESSION_KEY); } catch {}
    if (!/^[a-f0-9]{64}$/.test(saved || '')) throw new Error('This private app session is unavailable. Relaunch the app to open it.');
    return {bootstrap: '', token: saved};
  }
  // An add-server link (re-psn://add?server=...) reaches the page only through the launch exchange, already checked by the
  // app. It is checked again here and only ever fills in the Add server form: the person still presses Add server. The
  // name limit counts characters (code points), as the app does, not UTF-16 units.
  function addOfferFields(add) {
    if (!add || typeof add !== 'object' || typeof add.server !== 'string' || typeof add.name !== 'string') return null;
    const match = /^([a-z0-9.-]{1,253}|\[[0-9a-f:.]{2,45}\]):([1-9][0-9]{0,4})$/.exec(add.server);
    // The same characters the app refuses (Go's unicode.IsPrint): controls, format characters such as zero-width and
    // bidi marks, and spaces other than the plain space.
    if (!match || Number(match[2]) > 65535 || [...add.name].length > 64 || clean(add.name) !== add.name || /\p{C}|(?! )\p{Z}/u.test(add.name)) return null;
    const host = match[1].replace(/^\[|\]$/g, '');
    return {server: add.server, name: add.name.trim() || host.slice(0, 64)};
  }
  function addOfferNote(fields) { return 'A link filled in ' + fields.server + ' below. Nothing was saved, and the link\'s server was not contacted. Check the address, then press Add server to save it, or Cancel.'; }
  const LINK_REFUSED = 'A re-psn link was refused: it was not a valid re-psn:// link, so the app opened without it. Nothing was saved, and no server named in the link was contacted.';
  function addOfferElsewhere(fields) { return 'A link asked to add ' + fields.server + ' to Saved servers, which are on the Play page. Choose the Play or Both workspace, then open the link again. Nothing was saved, and the link\'s server was not contacted.'; }
  // A join link (re-psn://join?server=...&title=...&room=...) reaches the page the same way, already checked by the app. It is
  // checked again here and only preselects Play: the person still presses Save & check server, and the app starts no game.
  // The server is checked like the app's Go check for host names and IPv4: a host name whose labels are 1 to 63 letters,
  // digits and inner hyphens, the last starting with a letter and none in hex, octal or binary form or with a leading zero;
  // or a dotted IPv4 address without leading zeros; then a port from 1 to 65535. An IPv6 address only has to be in
  // brackets and use hex digits, colons and dots: this is looser than Go, which writes it in its one normal form.
  const MAX_ROOM = '18446744073709551615';
  function joinHost(host) {
    if (/^\[[0-9a-f:.]{2,45}\]$/.test(host)) return host.includes(':');
    const octets = host.split('.');
    if (octets.length === 4 && octets.every(o => /^(0|[1-9][0-9]{0,2})$/.test(o))) return octets.every(o => Number(o) <= 255);
    if (host.length > 253) return false;
    const labels = host.split('.');
    if (!labels.every(l => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(l))) return false;
    if (!/^[a-z]/.test(labels[labels.length - 1])) return false;
    return !labels.some(l => /^0x[0-9a-f]+$|^0o?[0-7]+$|^0b[01]+$/.test(l));
  }
  function joinOfferFields(join) {
    if (!join || typeof join !== 'object' || typeof join.server !== 'string' || typeof join.title !== 'string' || typeof join.room !== 'string') return null;
    const match = /^([a-z0-9.-]{1,253}|\[[0-9a-f:.]{2,45}\]):([1-9][0-9]{0,4})$/.exec(join.server);
    if (!match || !joinHost(match[1]) || Number(match[2]) > 65535 || !/^[A-Z0-9_-]{1,12}$/.test(join.title) || !/^[1-9][0-9]{0,19}$/.test(join.room)) return null;
    if (join.room.length === MAX_ROOM.length && join.room > MAX_ROOM) return null;
    return {server: join.server, title: join.title, room: join.room};
  }
  // saved is the saved server with this address now, or null when it is not in the list. acted is true once the person has
  // saved something since the link (this server became the Play target, or was added to Saved servers); target is true
  // when the saved Play target is this server and the Play boxes hold no unsaved edits.
  function joinOfferNote(fields, saved, acted = false, target = false) {
    const where = saved ? 'your saved server ' + saved.name + ' (' + fields.server + ')' : fields.server + ', which is not in your saved servers';
    const asks = 'A link asks you to join room ' + fields.room + ' of title ' + fields.title + ' on ' + where + '.';
    if (target) return asks + ' It is your Play target now. Press Save & check server to check it again and list its rooms for this title.';
    if (acted) return asks + ' Press Save & check server to make it your Play target and list its rooms.';
    return asks + ' It filled in the Game server, the title communication ID and the room to show. No server or setting was saved, and nothing has contacted the link\'s server. Press Save & check server to make it your Play target and list its rooms' + (saved ? '.' : ', or Fill in Add server to keep it in your list.');
  }
  function linkedRoomWords(room) { return 'Showing room ' + room + ' from a link.'; }
  function linkedRoomPendingWords(room) { return 'Room ' + room + ' will be shown after Save & check server.'; }
  // Whether the room a link set can be shown: 'none' without one; 'ready' once the last check was of the link's server and
  // finished after the link arrived (since, in ms); 'pending' before that, so an earlier check of another server is never
  // filtered and shown as if it were the link's room.
  function linkedRoomState(play, offer, room, since) {
    if (!room || !offer) return 'none';
    return play && play.address === offer.server && Number(play.checked_at) >= since ? 'ready' : 'pending';
  }
  // The connection doctor checks the saved game server, so it waits while the Play boxes hold unsaved edits.
  function doctorGate(dirty) { return dirty ? 'Save & check the server first; the doctor checks the saved game server.' : ''; }
  // What the person does next. game is a Games entry with this title on this server, or null; playable says a saved game
  // with this title has a program, so the Play button below can start it. A link never starts anything by itself.
  function joinLaunchNote(fields, game, playable = false) {
    if (playable) return 'Press Play to start the chosen game with this server, title and room. A game that reads PSNR_ROOM joins room ' + fields.room + ' itself; otherwise choose it in the game\'s online lobby. Copy room ID puts the number on your clipboard.';
    return 'The app starts a game only when you press Play on a saved game with a program. ' + (game ? 'Your game ' + game.name + ' uses this title on this server: press Use on it under Games for the line to give it, start it yourself' : 'Start the game for ' + fields.title + ' yourself with this server in its connection settings') + ', and choose room ' + fields.room + ' in the game\'s online lobby. Copy room ID puts the number on your clipboard.';
  }
  // Play's own checks of what it passes to a game, the same as the app's: a title ID of 4 capital letters, 5 digits, _ and
  // 2 digits, and a room number from 1 to 4294967295.
  const playTitle = t => typeof t === 'string' && /^[A-Z]{4}[0-9]{5}_[0-9]{2}$/.test(t);
  const playRoom = r => typeof r === 'string' && /^[1-9][0-9]{0,9}$/.test(r) && Number(r) <= 4294967295;
  // The saved games Play can start for a join link: those with the link's title ID and a program.
  function joinPlayGames(fields, games) { return (games || []).filter(g => g && g.title_id === fields.title && typeof g.program === 'string' && g.program !== ''); }
  // Which of choices (joinPlayGames, at least one) the join panel's list shows chosen: the one the person chose there
  // already, else the game last started with Play for the link's title (lastUsed is the state's last_used, title to name),
  // else the first. It only chooses; Play still has to be pressed and the program confirmed as before.
  function joinPlayChoice(choices, chosen, lastUsed, title) {
    const has = n => typeof n === 'string' && n !== '' && choices.some(g => g.name === n);
    const last = lastUsed && typeof lastUsed === 'object' && Object.prototype.hasOwnProperty.call(lastUsed, title) ? lastUsed[title] : '';
    return has(chosen) ? chosen : has(last) ? last : choices[0].name;
  }
  // Why Play cannot start a game for a join link, or '' when it can. saved is the saved server with the link's address.
  function joinPlayProblem(fields, saved) {
    if (!saved) return 'Play uses a link\'s server only once you saved it: press Fill in Add server, then Add server.';
    if (!playTitle(fields.title)) return 'The link\'s title ID ' + fields.title + ' is not in the form a game is given, such as NPWR00860_00, so Play cannot start a game for it.';
    if (!playRoom(fields.room)) return 'Room ' + fields.room + ' is too large a number to give a game, so Play cannot start a game for it.';
    return '';
  }
  // How long, in milliseconds, the join panel's Play still waits after a link was applied at joinAt (0 when it is ready).
  const JOIN_PLAY_DELAY = 1000;
  function joinPlayWait(joinAt, now) { const left = joinAt + JOIN_PLAY_DELAY - now; return left > 0 ? Math.min(left, JOIN_PLAY_DELAY) : 0; }
  // The words of the Games panel option that lets a program others can change be started, and what it risks.
  const ALLOW_SHARED_OPTION = 'Allow this program even though other users can change it or its folders';
  const ALLOW_SHARED_WARNING = 'Other users of this computer may be able to change this program or a folder it is in, and so what it runs: this game allows that (' + ALLOW_SHARED_OPTION + ').';
  const CONFIRM_TAIL = 'This confirms what you set in the Games panel; it is no protection against someone who holds this app\'s session token.';
  // The confirm dialog's text before Play first starts a program: the full path and each argument on its own line, as
  // entered. When the game allows a program others can change, the warning comes before the arguments, and the dialog
  // does not promise to notice a replaced file: another user could swap it between the check and the start. It promises
  // only what the app checks, and says what the confirmation is not.
  function playConfirmText(name, program, args, allowShared = false) {
    const list = Array.isArray(args) ? args.map(clean) : [];
    if (allowShared) {
      return 'Play starts ' + clean(program) + ' for ' + clean(name) + '.\n\n' + ALLOW_SHARED_WARNING + '\n\n' +
        (list.length ? 'Its arguments, one per line, as entered:\n' + list.join('\n') : 'It has no arguments.') +
        '\n\nThe app asks again if the program path, the arguments or that option change. It looks at the file again at every Play, but it cannot promise to notice a replaced file: another user could swap it just before it starts. ' + CONFIRM_TAIL;
    }
    return 'Play starts ' + clean(program) + ' for ' + clean(name) + (list.length ? ' with these arguments, one per line, as entered:\n' + list.join('\n') : ' with no arguments.') +
      '\n\nThe app asks again if the program path, the arguments or the option to allow a program others can change are changed, or if the file at that path is replaced or written to. ' + CONFIRM_TAIL;
  }
  // What Play starts, in full: the program path, its arguments, and the values it is given.
  function playStarts(game, values) {
    const vars = ['PSNR_SERVER=' + values.server].concat(values.title ? ['PSNR_TITLE=' + values.title] : [], values.room ? ['PSNR_ROOM=' + values.room] : []);
    const args = Array.isArray(game.args) && game.args.length ? ' with the arguments ' + game.args.map(a => '[' + a + ']').join(' ') : '';
    return 'Play starts ' + game.program + args + ' and gives it ' + vars.join(', ') + '.';
  }
  // The body of a Play request: the saved game by name and everything the page shows about what Play starts, so the app
  // can refuse when that changed (launch_key stands for the program and its arguments as shown). confirm is the token of the
  // confirmation just given, or ''.
  function playBody(game, values, link, confirm = '') {
    return {name: game.name, program: game.program, launch_key: game.launch_key || '', server: values.server, title: values.title || '', room: values.room || '', link: !!link, confirm};
  }
  // The body of Add game or Save changes. Arguments are kept exactly as typed, one per box; only empty boxes are left out.
  function gameFormBody({name, server, statusURL, player, title, program, args, allowShared}, replace) {
    const body = {name: name.trim(), server, status_url: statusURL || '', player_name: player.trim(), title_id: title.trim(), program: program.trim(), args: (args || []).filter(a => a !== ''), allow_shared: allowShared === true};
    if (replace) body.replace = replace;
    return body;
  }
  function joinOfferElsewhere(fields) { return 'A link asked to join room ' + fields.room + ' on ' + fields.server + ', which is done from the Play page. Choose the Play or Both workspace, then open the link again. No server or setting was saved, and nothing contacted the link\'s server.'; }
  async function openSession(capture, storage, fetcher, onAdd, onJoin) {
    if (!capture.bootstrap) return capture.token;
    const controller = new AbortController(), deadline = setTimeout(() => controller.abort(), 10000);
    try {
      const response = await fetcher('/api/open', {method: 'POST', headers: {Authorization: 'Bearer ' + capture.bootstrap, 'Content-Type': 'application/json'}, body: '{}', cache: 'no-store', credentials: 'omit', redirect: 'error', referrerPolicy: 'no-referrer', signal: controller.signal});
      const bytes = await responseBytes(response, 4096);
      if (!response.ok) throw new Error('This private launch link expired or was already used. Relaunch the app to open it.');
      const result = JSON.parse(new TextDecoder('utf-8', {fatal: true}).decode(bytes));
      if (!result || !/^[a-f0-9]{64}$/.test(result.token || '')) throw new Error('Invalid private session response.');
      try { storageHandle(storage).setItem(SESSION_KEY, result.token); } catch {} // Current tab can work without storage.
      const offer = result.link_refused === true ? {refused: true} : addOfferFields(result.add);
      if (offer && onAdd) onAdd(offer);
      const join = offer ? null : joinOfferFields(result.join);
      if (join && onJoin) onJoin(join);
      return result.token;
    } finally { clearTimeout(deadline); }
  }
  function catalogBody(text) {
    if (new TextEncoder().encode(text).length > 4 * 1024 * 1024) throw new Error('The catalog exceeds 4 MiB.');
    const preview = JSON.parse(text);
    if (!preview || typeof preview !== 'object' || Array.isArray(preview)) throw new Error('Choose a catalog JSON object.');
    // Keep the original text. The backend must see duplicate/unknown fields.
    return {catalog: text};
  }
  function base64(bytes) {
    if (bytes.length > MAX_ARCHIVE) throw new Error('The backup exceeds its size limit.');
    let binary = '';
    for (let i = 0; i < bytes.length; i += 32768) binary += String.fromCharCode(...bytes.subarray(i, i + 32768));
    return btoa(binary);
  }
  function clientAddress(address) {
    if (address.startsWith('0.0.0.0:')) return '127.0.0.1:' + address.slice(8);
    if (address.startsWith('[::]:')) return '[::1]:' + address.slice(5);
    return address;
  }
  function localBind(address) { return /^(127\.0\.0\.1|localhost|\[::1\]):\d+$/.test(address); }
  // What each kind of candidate address means for friends. The words are plain and say only what the kind implies.
  const INVITE_KINDS = {
    loopback: {label: 'Loopback', note: 'Only this computer can use it. Other computers cannot reach a loopback address.'},
    'link-local': {label: 'Link-local', note: 'Other computers cannot reach it: it is only for a direct cable or one network segment.'},
    private: {label: 'Private network', note: 'Works only for computers on the same network, or on the same VPN.'},
    shared: {label: 'Shared or overlay network', note: 'Works only for computers on the same overlay network or provider network, such as a VPN or a carrier-grade NAT. It is not reachable from the internet.'},
    unknown: {label: 'Address not recognised', note: 'This address could not be read as an IP address, so nothing is known about who can reach it.'},
    other: {label: 'May be reachable from outside', note: 'It may be reachable from outside, depending on your router and firewall. Nothing here has checked.'}
  };
  function inviteKind(kind) { return Object.prototype.hasOwnProperty.call(INVITE_KINDS, kind) ? INVITE_KINDS[kind] : INVITE_KINDS.other; }
  const INVITE_LOOPBACK_WARNING = 'Warning: only this computer can connect. Friends cannot reach this host while it listens on a loopback address. To let friends in, stop it and choose another listen address.';
  // True when the running host accepts only this computer. The server's answer wins; before it arrives the bind text decides.
  function inviteLoopbackOnly(state, invite) {
    if (invite && typeof invite.loopback_only === 'boolean') return invite.loopback_only;
    return !!state.host && !!state.host.running && localBind(state.host.address || '');
  }
  // The key to fetch the address list for, or '' when it must not be fetched: only while the Host page is showing a host this app runs.
  function inviteWanted(state, page) {
    const host = state && state.host;
    if (page !== 'host' || !host || !host.running || !host.address || !hosting(state.settings && state.settings.mode)) return '';
    return host.address + '|' + (host.started_at || 0);
  }
  const NOT_REPORTED = 'not reported';
  // Uptime in words from a whole number of seconds, or "not reported".
  function statusUptime(seconds) {
    if (typeof seconds !== 'number' || !isFinite(seconds) || seconds < 0) return NOT_REPORTED;
    const s = Math.floor(seconds), d = Math.floor(s / 86400), h = Math.floor(s % 86400 / 3600), m = Math.floor(s % 3600 / 60), plural = (n, w) => n + ' ' + w + (n === 1 ? '' : 's');
    if (s < 60) return plural(s, 'second');
    const parts = []; if (d) parts.push(plural(d, 'day')); if (h) parts.push(plural(h, 'hour')); if (m && !d) parts.push(plural(m, 'minute'));
    return parts.join(' ');
  }
  function statusCount(value) { return typeof value === 'number' && isFinite(value) ? String(value) : NOT_REPORTED; }
  function statusLimit(value) { return typeof value === 'number' && isFinite(value) ? (value === 0 ? 'no limit' : String(value)) : NOT_REPORTED; }
  // The labelled rows of the status list, from one answer. A missing field says "not reported" rather than 0.
  function statusRows(status) {
    const l = (status && status.limits) || {}, r = (status && status.refusals) || {}, s = status || {};
    return [
      ['Players online', statusCount(s.clients)], ['Rooms on the public list', statusCount(s.rooms)], ['Rooms not on the list', statusCount(s.unlisted)],
      ['Running for (timed by this app)', statusUptime(s.uptime_seconds)],
      ['Most rooms on the server', statusLimit(l.max_rooms)], ['Most rooms per player', statusLimit(l.max_player_rooms)], ['Most connections per address', statusLimit(l.max_conns_per_addr)],
      ['Most requests per second', statusLimit(l.max_req_rate)], ['Most UDP packets per second', statusLimit(l.max_udp_rate)],
      ['Connections turned away (too many from one address)', statusCount(r.tcp_conns_per_addr)], ['Requests turned away (too fast)', statusCount(r.tcp_req_rate)], ['UDP packets dropped or turned away', statusCount(r.udp_dropped)]
    ];
  }
  // One plain sentence from the limits and uptime the server reported; a field that was not sent (or a limit that is not a whole number) is left out, and '' when nothing was sent.
  function statusSummary(status) {
    const l = (status && status.limits) || {}, num = v => Number.isInteger(v) && v >= 0, parts = [];
    const add = (v, one, many, any) => { if (num(v)) parts.push(v === 0 ? 'any number of ' + any : v + ' ' + (v === 1 ? one : many)); };
    add(l.max_rooms, 'room in all', 'rooms in all', 'rooms in all'); add(l.max_player_rooms, 'room per player', 'rooms per player', 'rooms per player'); add(l.max_conns_per_addr, 'connection per address', 'connections per address', 'connections per address');
    const out = [];
    if (parts.length) out.push('This server says it allows ' + (parts.length > 1 ? parts.slice(0, -1).join(', ') + ' and ' + parts[parts.length - 1] : parts[0]) + '.');
    const up = statusUptime(status && status.uptime_seconds);
    if (up !== NOT_REPORTED) out.push('The app has timed it up for ' + up + '.');
    return out.join(' ');
  }
  // The key a status read belongs to; a different key (the host stopped or restarted) discards it.
  function statusKey(state) { const h = state && state.host; return h && h.running && h.address ? h.address + '|' + (h.started_at || 0) : ''; }
  function selectedRelay(state) {
    const relays = (state.profile && state.profile.relays) || [];
    const origin = (state.settings.social_origin || '').replace(/\/$/, '');
    return origin ? relays.find(r => r.origin.replace(/\/$/, '') === origin) : relays[relays.length - 1];
  }
  // How long ago a check finished, in plain words. Pure so it can be tested; render() feeds it the clock.
  function ageWords(checkedAt, now) {
    if (!checkedAt) return 'not checked';
    const seconds = Math.max(0, Math.floor((now - checkedAt) / 1000));
    if (seconds < 60) return seconds + ' s ago';
    if (seconds < 3600) return Math.floor(seconds / 60) + ' min ago';
    return 'over an hour ago';
  }
  // Check history of one saved server, from the summary the app computes from the results it keeps on this computer. The
  // sparkline is one character per check, oldest first: a block by ping band (the same bands as pingWord) or a cross.
  const HISTORY_BANDS = [[100, '▂', 'fast'], [250, '▅', 'OK'], [Infinity, '█', 'slow']];
  function historyRuns(h) { return h && Array.isArray(h.last) ? h.last.filter(r => Array.isArray(r) && r.length === 2).slice(-10) : []; }
  function historyBand(ms) { const n = Math.max(0, Math.round(Number(ms) || 0)); return HISTORY_BANDS.find(b => n < b[0]); }
  function historyCount(h) { const n = h ? Number(h.checks) : 0; return Number.isInteger(n) && n > 0 ? n : 0; }
  function historyLine(h) {
    const n = historyCount(h); if (!n) return '—';
    const r = Math.min(n, Math.max(0, Math.floor(Number(h.reachable) || 0)));
    const head = n === 1 ? (r ? 'Reachable at the one check so far' : 'Not reachable at the one check so far') : 'Reachable ' + r + ' of last ' + n;
    if (!r) return head;
    const best = Math.round(Number(h.best_ms) || 0), worst = Math.round(Number(h.worst_ms) || 0);
    return head + ' · ' + (r === 1 || best === worst ? best + ' ms' : 'best ' + best + ' ms, worst ' + worst + ' ms');
  }
  function historySpark(h) { return historyRuns(h).map(([status, ms]) => status === 1 ? historyBand(ms)[1] : '✕').join(''); }
  function historySparkLabel(h) {
    const runs = historyRuns(h); if (!runs.length) return '';
    const words = runs.map(([status, ms]) => status === 1 ? historyBand(ms)[2] : 'not reachable');
    return runs.length === 1 ? 'Last check: ' + words[0] : 'Last ' + runs.length + ' checks, oldest first: ' + words.join(', ');
  }
  function historyAge(h, now) { return h && h.last_at > 0 ? 'Checked ' + ageWords(h.last_at, now) : ''; }
  // The words of the in-page step before Clear history deletes the results of every saved server.
  function historyClearWords(entries) {
    const count = (entries || []).filter(e => historyCount(e && e.history) > 0).length;
    if (!count) return {count, text: 'There is no check history to clear.'};
    return {count, text: 'This deletes the kept check results of ' + (count === 1 ? '1 saved server' : count + ' saved servers') + ' on this computer. Your saved servers and their latest result stay.'};
  }
  // The first-run checklist rows, computed from state only. Nothing here contacts anything: `page` is where the button goes.
  function setupSteps(state) {
    const s = state.settings || {}, host = state.host || {}, play = state.play || {}, steps = [];
    if (personal(s.mode)) {
      const hasServer = !!(s.server || s.status_url);
      steps.push({id: 'server', title: 'Server', done: hasServer, detail: hasServer ? (s.server || s.status_url) : 'Choose a game server or a status URL on the Play page.', page: 'play', button: 'Open Play page'});
      steps.push({id: 'name', title: 'Your name', done: !!s.name, detail: s.name ? '"' + s.name + '". Not checked, not protected by a password.' : 'Optional. Set an online ID in Settings. It is not checked and has no password.', page: 'settings', button: 'Open Settings'});
      steps.push({id: 'check', title: 'Check the server', done: !!play.checked_at, detail: 'Opens a short connection and asks who is there. It does not start a game.', page: 'play', button: 'Open Play page'});
    }
    if (hosting(s.mode)) {
      const bind = host.address || s.host_address || '127.0.0.1:36100', local = localBind(bind);
      steps.push({id: 'listen', title: 'Listen address', done: true, detail: bind + (local ? '. Friends cannot reach it.' : '.'), page: 'host', button: 'Open Host page'});
      steps.push({id: 'running', title: 'Host running', done: !!host.running, detail: host.running ? 'Running on ' + host.address + '.' : 'Not running. Start it on the Host page.', page: 'host', button: 'Open Host page'});
      const shared = !!host.running && !!host.address && !localBind(host.address);
      steps.push({id: 'share', title: 'Address to give friends', done: shared, detail: shared ? 'Friends on your network type ' + host.address + '.' : 'Listen on a non-loopback address to let friends connect.', page: 'host', button: 'Open Host page'});
    }
    return steps;
  }
  // Find on my network. The list comes from the network, so every row is cleaned and the count capped again here.
  const LAN_MAX = 16;
  // The port typed in a "host:port" box, or 0 when there is none or it is out of range (the app then uses the saved server's port, else 36100).
  function lanPortFrom(value) {
    const match = /^(?:\[[^\]]*\]|[^:\s]*):(\d{1,5})$/.exec(String(value == null ? '' : value).trim());
    if (!match) return 0;
    const port = Number(match[1]);
    return port >= 1 && port <= 65535 ? port : 0;
  }
  // The rows shown for a search answer: address, and the words after it. Pure, so it can be tested.
  function lanRows(list) {
    const rows = [];
    for (const e of Array.isArray(list) ? list : []) {
      if (rows.length >= LAN_MAX) break;
      if (!e || typeof e.address !== 'string' || !clean(e.address)) continue;
      const players = Number.isFinite(e.players) && e.players >= 0 ? Math.floor(e.players) : null, version = clean(e.version).slice(0, 12);
      const words = [clean(e.name).slice(0, 24) || 'unnamed server', players === null ? '' : players + (players === 1 ? ' player' : ' players'), version ? 'version ' + version : ''].filter(Boolean);
      rows.push({address: clean(e.address).slice(0, 64), label: words.join(' \u00b7 ')});
    }
    return rows;
  }
  // What to say under the button. `asked` is true once a search finished since the last settings change.
  function lanNote(asked, count) {
    if (!asked) return '';
    if (count === 0) return 'No server answered. Only servers on this network that have discovery turned on reply, and a broadcast does not cross a router. You can still type an address yourself.';
    return count + (count === 1 ? ' server answered' : ' servers answered') + '. Use fills the Game server box; nothing is saved until you press Save & check server. Names and counts are what each server says about itself and are not verified.';
  }
  // The connection doctor's answer, as the page shows it. Every word comes from the app's own Go side, but it is still
  // cleaned and bounded here, and a result the page does not know is shown as "could not tell", never as OK.
  const DOCTOR_WORDS = {pass: ['\u2713 OK', 'tone-good'], warn: ['! Check', 'tone-warn'], fail: ['\u2715 Problem', 'tone-alert'], unknown: ['? Could not tell', ''], skipped: ['\u2013 Not tried', '']};
  function doctorWord(result) { return Object.prototype.hasOwnProperty.call(DOCTOR_WORDS, result) ? DOCTOR_WORDS[result] : DOCTOR_WORDS.unknown; }
  function doctorSteps(d) {
    const steps = d && Array.isArray(d.steps) ? d.steps : [];
    return steps.slice(0, 8).filter(s => s && typeof s.title === 'string').map(s => ({
      title: clean(s.title).slice(0, 80),
      result: Object.prototype.hasOwnProperty.call(DOCTOR_WORDS, s.result) ? s.result : 'unknown',
      detail: clean(s.detail).slice(0, 1200),
      advice: (Array.isArray(s.advice) ? s.advice : []).slice(0, 6).map(a => clean(a).slice(0, 600)).filter(Boolean)
    }));
  }
  // What to say above the checklist: before a run, while it runs, after it, or why it could not run.
  function doctorNote(d, running, server) {
    if (running) return 'Checking ' + clean(server) + '. This takes up to about 15 seconds.';
    if (d && d.error) return clean(d.error);
    if (d) return clean(d.summary) || 'The doctor finished.';
    if (!server) return 'Save a game server address first. The doctor checks the saved game server, not a status URL.';
    return 'Not run yet. It checks the saved game server, ' + clean(server) + '.';
  }
  async function responseBytes(response, limit) {
    const declared = Number(response.headers.get('Content-Length'));
    if (declared > limit) throw new Error('The response exceeds its size limit.');
    const reader = response.body && response.body.getReader();
    if (!reader) { const b = new Uint8Array(await response.arrayBuffer()); if (b.length > limit) throw new Error('The response exceeds its size limit.'); return b; }
    const chunks = []; let length = 0;
    try {
      for (;;) { const part = await reader.read(); if (part.done) break; length += part.value.length; if (length > limit) throw new Error('The response exceeds its size limit.'); chunks.push(part.value); }
    } catch (error) { await reader.cancel().catch(() => {}); throw error; }
    finally { reader.releaseLock(); }
    const bytes = new Uint8Array(length); let offset = 0;
    for (const chunk of chunks) { bytes.set(chunk, offset); offset += chunk.length; }
    return bytes;
  }
  function makeAPI(token, fetcher, windowKey = '') {
    async function request(path, body, binary = false) {
      if (path !== '/api/state' && !ROUTES.has(path) || path === '/api/state' && body !== undefined) throw new Error('Unsupported local action.');
      const controller = new AbortController();
      const deadline = setTimeout(() => controller.abort(), path === '/api/servers/check-all' ? CHECK_ALL_MS : 30000);
      try {
        const headers = {Authorization: 'Bearer ' + token};
        if (windowKey) headers[WINDOW_HEADER] = windowKey;
        const options = {method: body === undefined ? 'GET' : 'POST', headers, cache: 'no-store', credentials: 'omit', redirect: 'error', referrerPolicy: 'no-referrer', signal: controller.signal};
        if (body !== undefined) { headers['Content-Type'] = 'application/json'; options.body = JSON.stringify(body); }
        const response = await fetcher(path, options);
        if (binary && response.ok && (response.headers.get('Content-Type') || '').split(';')[0] !== 'application/octet-stream') throw new Error('The app did not return an encrypted backup.');
        const bytes = await responseBytes(response, binary && response.ok ? MAX_ARCHIVE : MAX_JSON);
        if (!response.ok) {
          let message = 'Local request failed (HTTP ' + response.status + ').';
          try { const problem = JSON.parse(new TextDecoder('utf-8', {fatal: true}).decode(bytes)); if (typeof problem.error === 'string') { message = clean(problem.error).split(token).join('[redacted]'); if (windowKey) message = message.split(windowKey).join('[redacted]'); } } catch {}
          const error = new Error(response.status === 401 ? 'Your private app session expired. Relaunch the app to open a new session.' : message);
          error.status = response.status; throw error;
        }
        if (binary && (bytes.length < 52 || new TextDecoder().decode(bytes.subarray(0, 8)) !== 'RPSNBAK1')) throw new Error('The app did not return a supported encrypted backup.');
        return binary ? bytes : JSON.parse(new TextDecoder('utf-8', {fatal: true}).decode(bytes));
      } catch (error) { if (controller.signal.aborted) throw new Error('The local action timed out. Refresh to check its outcome before retrying.'); throw error; }
      finally { clearTimeout(deadline); }
    }
    return {state: () => request('/api/state'), post: (path, body = {}) => request(path, body), export: passphrase => request('/api/profile/export', {passphrase}, true)};
  }
  // The line to give a game, from a server address and an optional online ID, or '' when the address is not a plain host name or
  // address and port: such an address is never put in a line meant for a shell. The app never runs the line.
  const plainServer = s => /^[A-Za-z0-9._:\[\]-]+$/.test(s);
  const plainName = s => /^[A-Za-z0-9_-]{3,16}$/.test(s);
  function gameLine(server, player) {
    if (typeof server !== 'string' || !plainServer(server) || (player && !plainName(player))) return '';
    return 'PS3_NET_ONLINE=1 PSNR_SERVER=' + server + (player ? ' PS3_NP_ONLINE_ID=' + player : '');
  }
  // The banner for a notice the server sent during the last check, such as a restart warning, or '' for none. The text
  // is the server's and is only ever set as text. A stop time already past says so instead of a time.
  function noticeLine(notice, now) {
    if (!notice || typeof notice.text !== 'string' || !notice.text) return '';
    const line = 'Message from the server: ' + notice.text;
    const at = Number(notice.stops_at);
    if (!(at > 0)) return line;
    return line + (at <= now ? ' (its stop time has passed)' : ' (stopping about ' + new Date(at).toLocaleTimeString() + ')');
  }
  // Custom colours: eight named slots per mode, #rrggbb only. The contrast sums are the status page's (server/status.js)
  // and config.Contrast in Go; a text slot below 4.5:1 on the background or the surface gets a written warning.
  const COLOUR_SLOTS = ['background', 'surface', 'text', 'muted', 'accent', 'good', 'warn', 'bad'];
  const COLOUR_MODES = ['dark', 'light'];
  const MIN_CONTRAST = 4.5;
  const validColour = value => typeof value === 'string' && /^#[0-9a-fA-F]{6}$/.test(value);
  function contrast(a, b) {
    const luminance = colour => {
      const channels = colour.slice(1).match(/../g).map(x => parseInt(x, 16) / 255)
        .map(x => x <= .04045 ? x / 12.92 : ((x + .055) / 1.055) ** 2.4);
      return channels[0] * .2126 + channels[1] * .7152 + channels[2] * .0722;
    };
    const x = luminance(a), y = luminance(b);
    return (Math.max(x, y) + .05) / (Math.min(x, y) + .05);
  }
  // One mode's colours with every slot filled: a valid value in lower case, else the default for that slot.
  function colourSet(values, defaults) {
    const out = {};
    for (const slot of COLOUR_SLOTS) out[slot] = validColour(values && values[slot]) ? values[slot].toLowerCase() : defaults[slot];
    return out;
  }
  // The written warnings for one mode: slots that are not #rrggbb (the default is used), then text pairs below 4.5:1.
  function colourWarnings(values, defaults) {
    const lines = [];
    for (const slot of COLOUR_SLOTS) if (!validColour(values && values[slot])) lines.push(slot + ' is not #rrggbb; the default ' + defaults[slot] + ' is used.');
    const set = colourSet(values, defaults);
    for (const slot of COLOUR_SLOTS.slice(2)) for (const ground of ['background', 'surface']) {
      const ratio = contrast(set[slot], set[ground]);
      if (ratio < MIN_CONTRAST) lines.push(slot + ' on ' + ground + ' is ' + (Math.floor(ratio * 10) / 10).toFixed(1) + ':1, below 4.5:1; it may be hard to read.');
    }
    return lines;
  }
  // a mixed toward b by t (0 to 1), as #rrggbb.
  function mixColour(a, b, t) {
    const channel = (c, i) => parseInt(c.slice(1 + 2 * i, 3 + 2 * i), 16);
    return '#' + [0, 1, 2].map(i => Math.round(channel(a, i) + (channel(b, i) - channel(a, i)) * t).toString(16).padStart(2, '0')).join('');
  }
  // The page's CSS variables each slot sets. Headings (--strong) follow text, small labels (--detail) muted, alerts bad;
  // hover follows surface, moved a little toward text. --frame and --line are not slots and always keep the preset.
  const COLOUR_DERIVED = {background: ['--page'], surface: ['--panel', '--hover'], text: ['--text', '--strong'], muted: ['--muted', '--detail'],
    accent: ['--accent'], good: ['--good'], warn: ['--warn'], bad: ['--bad', '--alert']};
  // The CSS variables to set for one mode's colours: only those derived from a slot that differs from the default, so
  // every other variable keeps the stylesheet's exact preset value. null when no slot differs.
  function colourVars(values, defaults) {
    const set = colourSet(values, defaults), out = {};
    const value = {'--page': set.background, '--panel': set.surface, '--hover': mixColour(set.surface, set.text, .12), '--text': set.text, '--strong': set.text,
      '--muted': set.muted, '--detail': set.muted, '--accent': set.accent, '--good': set.good, '--warn': set.warn, '--bad': set.bad, '--alert': set.bad};
    for (const slot of COLOUR_SLOTS) if (set[slot] !== defaults[slot]) for (const name of COLOUR_DERIVED[slot]) out[name] = value[name];
    return Object.keys(out).length ? out : null;
  }
  // The text a player copies to move colours: small JSON with both modes, every slot filled.
  function exportColours(dark, light, defaults) {
    return JSON.stringify({re_psn_colours: 1, dark: colourSet(dark, defaults.dark), light: colourSet(light, defaults.light)}, null, 1);
  }
  // Reads pasted colours. A mode or slot that is missing or not #rrggbb takes the default and is named in fellBack.
  function importColours(text, defaults) {
    if (typeof text !== 'string' || text.length > 4096) throw new Error('Paste the exported colours (at most 4096 characters).');
    let value;
    try { value = JSON.parse(text); } catch { throw new Error('This is not exported colours: it is not JSON.'); }
    if (!value || typeof value !== 'object' || Array.isArray(value) || value.re_psn_colours !== 1) throw new Error('This is not exported colours: re_psn_colours 1 is missing.');
    const out = {fellBack: []};
    for (const mode of COLOUR_MODES) {
      const present = value[mode] && typeof value[mode] === 'object' && !Array.isArray(value[mode]), given = present ? value[mode] : {};
      out[mode] = colourSet(given, defaults[mode]);
      if (!present) { out.fellBack.push('all of ' + mode); continue; }
      for (const slot of COLOUR_SLOTS) if (!validColour(given[slot])) out.fellBack.push(mode + ' ' + slot);
    }
    return out;
  }
  // Home's Check never reads the Play page's unsaved boxes: with unsaved or invalid edits it sends the person to Play instead.
  const homeCheckGate = (dirty, valid) => dirty || !valid ? 'go-play' : 'check';
  const exported = {homeCheckGate, noticeLine, filterRooms, buildWords, displayName, memberLabels, nowPlaying, nowPlayingWords, nowPlayingLine, copyAddressNote, copyAddressLabel, statusWord, hostWord, statusTone, pingWord, pingTone, gameLine, MAX_ARCHIVE, SESSION_KEY, personal, hosting, ageWords, historyLine, historySpark, historySparkLabel, historyAge, historyClearWords, setupSteps, roomsNote, failureHints, copyText, lanPortFrom, lanRows, lanNote, inviteKind, inviteLoopbackOnly, inviteWanted, statusUptime, statusSummary, statusRows, statusKey, readGuard, clean, fragmentToken, takeToken, openSession, windowKeyOf, windowOnlyNote, WINDOW_HEADER, WINDOW_ONLY_NOTE, catalogBody, base64, clientAddress, localBind, selectedRelay, responseBytes, makeAPI, serverFormBody, doctorWord, doctorSteps, doctorNote, addOfferFields, addOfferNote, addOfferElsewhere, LINK_REFUSED, joinOfferFields, joinOfferNote, joinLaunchNote, joinOfferElsewhere, linkedRoomWords, linkedRoomPendingWords, linkedRoomState, doctorGate, COLOUR_SLOTS, COLOUR_DERIVED, validColour, contrast, colourSet, colourWarnings, mixColour, colourVars, exportColours, importColours, joinPlayGames, joinPlayChoice, joinPlayProblem, joinPlayWait, playConfirmText, ALLOW_SHARED_OPTION, playStarts, playBody, playTitle, playRoom, gameFormBody};
  if (typeof module !== 'undefined' && module.exports) module.exports = exported;
  if (typeof document === 'undefined') return;

  const $ = id => document.getElementById(id);
  // Write only when the text changes, so a poll that finds nothing new leaves selections and live regions alone.
  const text = (id, value) => { const target = $(id), next = clean(value); if (target.textContent !== next) target.textContent = next; };
  const show = (id, visible) => { $(id).hidden = !visible; };
  const stamp = ms => ms ? new Date(ms).toLocaleString() : 'Not checked';
  const node = (tag, value, className) => { const n = document.createElement(tag); if (value !== undefined) n.textContent = clean(value); if (className) n.className = className; return n; };
  // A room's members as one element holding one element per member, separated by commas, so a name cannot forge a neighbour.
  const memberList = (tag, room, className) => {
    const list = node(tag, undefined, className);
    memberLabels(room).forEach((m, i) => {
      if (i) list.append(node('span', ', '));
      const member = node('span', undefined, 'member');
      member.append(node('span', m.name, 'member-name'));
      if (m.mark) member.append(node('span', ' ' + m.mark, 'member-mark'));
      else if (m.tag) member.append(node('span', ' ' + m.tag, 'member-tag'));
      list.append(member);
    });
    return list;
  };
  let state, api, currentPage = 'home', busy = false, reading = false, authenticated = false, stopped = false;
  let settingsDirty = false, playDirty = false, hostDirty = false, rawCatalog = '', catalogSequence = 0;
  let lanAsked = false, lanMessage = '', lanSearching = false, lanConfirming = false, lanShown = '', historyConfirming = false;
  let friendsKey = '', trophiesKey = '', playKey = '', serversKey = '', gamesKey = '', gameServerKey = '', setupKey = '', setupLeft = false;
  const generations = readGuard();
  function message(value, error = false) { const id = error ? 'error' : 'notice'; text(id, value); show(id, !!value); if (!error) show('error', false); }
  function fail(error) {
    if (error.status === 401) { authenticated = false; try { sessionStorage.removeItem(SESSION_KEY); } catch {} }
    message(error.message || 'The action could not finish. Refresh to check its outcome.', true);
    if (error.status === 401) text('bridge-state', 'Private session unavailable');
  }
  function controls() {
    const blocked = busy || !authenticated || stopped || !state;
    for (const button of document.querySelectorAll('[data-mutates]')) button.disabled = blocked;
    for (const button of document.querySelectorAll('form button[type="submit"]')) button.disabled = blocked;
    $('refresh-state').disabled = busy || reading || !authenticated || stopped;
    $('content').setAttribute('aria-busy', String(busy));
    if (!state) return;
    const profile = !!state.profile, friendReady = profile && !!state.settings.social_origin && personal(state.settings.mode);
    $('grant-start').disabled = blocked || !profile || !state.profile.titles || !state.profile.titles.length;
    $('grant-revoke').disabled = blocked || !state.grant.active;
    $('catalog-form').querySelector('button').disabled = blocked || !profile || !rawCatalog;
    $('friends-refresh').disabled = blocked || !friendReady;
    $('friend-register').disabled = blocked || !friendReady;
    $('friend-request-form').querySelector('button').disabled = blocked || !friendReady;
    for (const button of $('friend-groups').querySelectorAll('button')) button.disabled = blocked || !friendReady;
    $('export-form').querySelector('button').disabled = blocked || !profile;
    $('restore-form').querySelector('button').disabled = blocked || profile;
    $('host-start').disabled = blocked || state.host.running || !state.host.available;
    $('host-stop').disabled = blocked || !state.host.running;
    $('overview-host-stop').hidden = !state.host.running; $('overview-host-stop').disabled = blocked || !state.host.running;
    $('overview-check').disabled = blocked;
    $('doctor-run').disabled = blocked || !state.settings.server || playDirty;
    text('doctor-dirty', doctorGate(playDirty)); show('doctor-dirty', playDirty);
    $('use-host').disabled = blocked || state.settings.mode !== 'both' || !state.host.running;
  }
  async function action(fn, success) {
    if (busy || !authenticated || stopped || !state) return;
    generations.invalidate(); // A later action outranks any outstanding local GET.
    busy = true; controls(); show('error', false); show('notice', false);
    try { const next = await fn(); if (next && next.settings) render(next); if (success && next != null) message(success); }
    catch (error) { fail(error); }
    finally { busy = false; controls(); }
  }
  function confirm(title, description, accept = 'Continue') {
    text('confirm-title', title); text('confirm-description', description); text('confirm-accept', accept);
    const dialog = $('confirm-dialog'); dialog.returnValue = 'cancel';
    return new Promise(resolve => {
      // The buttons close the dialog themselves, so the answer never depends on form submission (the page's CSP has form-action 'none').
      const buttons = [...dialog.querySelectorAll('button[value]')], answer = event => { event.preventDefault(); dialog.close(event.currentTarget.value); };
      for (const button of buttons) button.addEventListener('click', answer);
      dialog.addEventListener('close', () => { for (const button of buttons) button.removeEventListener('click', answer); resolve(dialog.returnValue === 'accept'); }, {once: true});
      dialog.showModal();
    });
  }
  function navigate(page, focus = true) {
    if (!state) return;
    if (['play', 'trophies', 'friends', 'profile'].includes(page) && !personal(state.settings.mode)) page = 'home';
    if (page === 'host' && !hosting(state.settings.mode)) page = 'home';
    currentPage = page;
    for (const section of document.querySelectorAll('.page')) section.hidden = section.id !== 'page-' + page;
    for (const button of document.querySelectorAll('.navigation [data-page]')) { if (button.dataset.page === page) button.setAttribute('aria-current', 'page'); else button.removeAttribute('aria-current'); }
    renderInvite(); renderHostStatus();
    if (focus) { const title = $('page-' + page).querySelector('h1'); title.tabIndex = -1; title.focus(); }
  }
  const settingFields = {mode: 'setting-mode', theme: 'setting-theme', name: 'setting-name', server: 'setting-server', status_url: 'setting-status-url', social_origin: 'setting-social-origin', social_ca_file: 'setting-social-ca', host_address: 'setting-host-address', host_relay: 'setting-host-relay'};
  function fillSettings(force = false) {
    if (!settingsDirty || force) { for (const [key, id] of Object.entries(settingFields)) { if (key === 'host_relay') $(id).checked = !!state.settings[key]; else $(id).value = state.settings[key] || (key === 'mode' ? 'play' : key === 'theme' ? 'dark' : ''); } }
    if (!playDirty || force) { $('play-server').value = state.settings.server || ''; $('play-status-url').value = state.settings.status_url || ''; }
    if (!hostDirty || force) { $('host-bind').value = state.settings.host_address || '127.0.0.1:36100'; $('host-relay').checked = !!state.settings.host_relay; }
    text('settings-dirty', settingsDirty ? 'Unsaved edits' : 'Saved');
    syncPicked();
  }
  // setup_done has no form control, so it is carried over here; otherwise saving Settings would reset it.
  function draftSettings() { const out = {}; for (const [key, id] of Object.entries(settingFields)) out[key] = key === 'host_relay' ? $(id).checked : $(id).value.trim(); out.setup_done = !!state.settings.setup_done; return out; }
  async function saveSettings(next, discard = false) {
    let stop = false;
    if (next.mode === 'play' && state.host.running) { if (!await confirm('Stop your owned host?', 'Switching to Play will stop the server this app is hosting. Your separate Play target and local profile are kept.', 'Stop host & switch')) return null; stop = true; }
    const result = await api.post('/api/settings', {...next, stop_host: stop}); lanAsked = false; lanMessage = '';
    if (discard) settingsDirty = playDirty = hostDirty = false;
    return result;
  }
  // What the last check found, in plain words, so an empty list is not mistaken for an empty server. Pure: reads the
  // play snapshot only. Returns '' when there is nothing to add.
  function roomsNote(p) {
    if (!p || p.status !== 'reachable') return '';
    const lines = [];
    if (p.source === 'status_page') {
      if (!(p.rooms || []).length) lines.push(p.titled ? 'The status page lists no public rooms for this title ID.' : 'The status page lists no public rooms.');
      if (p.unlisted > 0) lines.push('The status page counts ' + p.unlisted + (p.unlisted === 1 ? ' unlisted room' : ' unlisted rooms') + ' on this server' + (p.titled ? ', for any title' : '') + ', without names.');
    } else if (!p.titled) {
      lines.push((p.status_fallback ? 'The status URL could not be read, so only the game connection was used. ' : '') + 'The server was reached, but no rooms are listed because no title ID or status URL was set. Set one and check again.');
    } else if (!(p.rooms || []).length) {
      lines.push((p.status_fallback ? 'The status URL could not be read, so only the game connection was used. ' : '') + 'The server was reached and lists no rooms for this title ID.');
    } else if (p.status_fallback) {
      lines.push('The status URL could not be read, so these rooms come from the game connection.');
    }
    return lines.join(' ');
  }
  // Things that may explain a failed check, chosen by the failure kind the backend reports. Wording says "may": the app
  // cannot see why a connection failed, so this is a list of places to look, not a diagnosis.
  function failureHints(p) {
    if (!p || p.status !== 'unavailable') return [];
    const hints = [], kind = ['refused', 'timeout', 'status'].includes(p.kind) ? p.kind : 'other';
    if (kind === 'refused') hints.push('The port may be wrong.', 'The server may not be running.');
    else if (kind === 'timeout') hints.push('A firewall or router may be blocking the port, or not forwarding it to the server.', 'The address may be wrong, or the computer may be off or on another network.');
    else if (kind === 'status') hints.push('The status URL may be mistyped or may not point at a status page.', 'The server may not be running.');
    else hints.push('The port may be wrong, or the address may not be a re-psn server.', 'The server may not be running.');
    if (p.used_status_url || kind === 'status') hints.push('The status page may need an access token. A token file can be named in the settings file; see the app README.');
    return hints;
  }
  // Copies text with the clipboard object it is given (the browser's, or a stand-in in tests). Browsers and webviews may
  // refuse, so the answer is 'copied' or 'manual'; on 'manual' the caller selects the text and asks the person to copy it.
  async function copyText(value, clipboard) {
    if (!value) return 'manual';
    try {
      if (clipboard && typeof clipboard.writeText === 'function') { await clipboard.writeText(value); return 'copied'; }
    } catch {}
    return 'manual';
  }
  // Client-side only: narrows the rooms already fetched by Check. Nothing is contacted, saved or marked as an edit.
  // linkedRoom is a room ID a join link set: only the room with exactly that ID is kept. The typed filter is separate.
  function filterRooms(rooms, text, freeOnly, linkedRoom) {
    const q = String(text || '').trim().toLowerCase();
    return (rooms || []).filter(r => (!linkedRoom || String(r.id) === linkedRoom) && (!q || String(r.title || '').toLowerCase().includes(q) || String(r.id || '').toLowerCase().includes(q)) && (!freeOnly || r.current < r.max));
  }
  // Players across the public rooms of the last Check; null when there is no snapshot.
  function nowPlaying(rooms) {
    if (!Array.isArray(rooms)) return null;
    return {players: rooms.reduce((n, r) => n + (Number.isFinite(r.current) ? r.current : 0), 0), rooms: rooms.length};
  }
  function nowPlayingWords(np) {
    if (!np) return 'Not checked';
    return np.players + (np.players === 1 ? ' player in ' : ' players in ') + np.rooms + (np.rooms === 1 ? ' room' : ' rooms') + ' (from the last check)';
  }
  // The Home card line. Counts only when the last check was reachable and actually read a room list (a status page, or a
  // title ID for the game connection; the same facts roomsNote uses), so a server that was not reached, or a check with
  // no title ID or status URL, is never shown as an empty server.
  function nowPlayingLine(p) {
    if (!p || !p.checked_at) return 'Not checked';
    const listed = p.status === 'reachable' && (p.source === 'status_page' || !!p.titled) && Array.isArray(p.rooms);
    return listed ? nowPlayingWords(nowPlaying(p.rooms)) : 'No room list from the last check';
  }
  function tableRows(id, rows, count, empty, cells) {
    const target = $(id), fragment = document.createDocumentFragment();
    for (const row of rows || []) { const tr = node('tr'); for (const value of cells(row)) { const td = node('td'); if (value instanceof Node) td.append(value); else td.textContent = clean(value); tr.append(td); } fragment.append(tr); }
    if (!(rows || []).length) { const tr = node('tr'), td = node('td', empty, 'empty'); td.colSpan = count; tr.append(td); fragment.append(tr); }
    target.replaceChildren(fragment);
  }
  // Status words are a glyph and a word, so they never rely on colour alone.
  function statusWord(status) { return status === 'reachable' ? '● Reachable' : status === 'unavailable' ? '✕ Unavailable' : '○ Not checked'; }
  function hostWord(running) { return running ? '● Running' : '○ Not running'; }
  // Colour is a second signal on top of the words: good, warning or alert tone for a status or a latency.
  function statusTone(status) { return status === 'reachable' ? 'tone-good' : status === 'unavailable' ? 'tone-alert' : ''; }
  // Latency bands for the Ping column: under 100 ms is Fast, under 250 ms is OK, anything more is Slow.
  function pingWord(ms) { const n = Math.round(Number(ms)); if (!(n > 0)) return ''; return n + ' ms · ' + (n < 100 ? 'Fast' : n < 250 ? 'OK' : 'Slow'); }
  function pingTone(ms) { const n = Math.round(Number(ms)); return !(n > 0) ? '' : n < 100 ? 'tone-good' : n < 250 ? 'tone-warn' : 'tone-alert'; }
  // A room's compatibility key (the game's build and mods) as a short suffix: the first 8 characters, or nothing.
  function buildWords(key) { const k = typeof key === 'string' ? key.slice(0, 8) : ''; return k ? ' · build ' + k : ''; }
  // A player's name as the app shows it, by the same allow list as the server's status page and the app's Go views
  // (DisplayName): each ASCII letter, digit, '-' and '_' (the characters of a PSN online ID) is kept and every other
  // character becomes one '?', so a name cannot hold a mark, a tag, a comma, a lookalike or a bidi or zero-width character.
  // Nothing is removed. Display only: the data keeps the name as sent.
  function displayName(name) { return Array.from(String(name ?? ''), ch => /^[A-Za-z0-9_-]$/.test(ch) ? ch : '?').join(''); }
  // One entry per member: the name by the display rule, and the signed-in mark or the server's display tag (only 4
  // lowercase hex characters), which the page draws as elements of their own. A server before display tags gives names only.
  function memberLabels(room) {
    const members = Array.isArray(room?.members) ? room.members : [], tags = Array.isArray(room.tags) ? room.tags : [], signed = Array.isArray(room.signed_in) ? room.signed_in : [];
    return members.map((name, i) => ({name: displayName(name), mark: signed[i] === true ? '✓' : '',
      tag: signed[i] !== true && typeof tags[i] === 'string' && /^[0-9a-f]{4}$/.test(tags[i]) ? '·' + tags[i] : ''}));
  }
  function renderRooms() {
    const all = state.play.rooms || [], text_ = $('rooms-filter-text').value, free = $('rooms-filter-free').checked;
    // Until the link's server has been checked the table is left empty with a line saying so, never the previous server's rooms.
    const linked = linkedRoomState(state.play, joinOffer, linkedRoom, joinAt), pending = linked === 'pending';
    const shown = pending ? [] : filterRooms(all, text_, free, linkedRoom), filtering = !!text_.trim() || free || !!linkedRoom;
    text('rooms-linked-note', pending ? linkedRoomPendingWords(linkedRoom) : linked === 'ready' ? linkedRoomWords(linkedRoom) : ''); show('rooms-linked', linked !== 'none');
    tableRows('rooms-body', shown, 4, pending ? linkedRoomPendingWords(linkedRoom) : all.length && filtering ? 'No rooms match this filter.' : 'No room snapshot. Check a server to load its public rooms.', r => [r.id, r.title + buildWords(r.compat_key), r.current + '/' + r.max, memberList('span', r)]);
    text('rooms-filter-note', filtering && all.length && !pending ? 'Showing ' + shown.length + ' of ' + all.length : '');
  }
  // The watched servers list is rebuilt when a feed changes (a room's age changes on every poll), so open Members and the
  // focused control are carried over by key: a keyboard or screen-reader user keeps their place.
  let partnersKey = '', partnerDetails = new Map(), partnerFocus = new Map();
  // Title IDs match without regard to letter case; servers report them in upper case.
  const titleKey = value => String(value || '').trim().replace(/[a-z]+/g, m => m.toUpperCase());
  function renderPartners() {
    const feeds = state.partners || [];
    show('watched-servers', feeds.length > 0);
    const names = new Map();
    for (const game of savedGames().entries) {
      const id = titleKey(game.title_id);
      if (id && !names.has(id)) names.set(id, game.name);
    }
    const playTitle = titleKey($('play-title-id').value), now = Date.now();
    const target = [state.settings?.server || '', state.settings?.status_url || ''];
    const ages = feeds.map(feed => feed.status === 'out_of_date' ? ageWords(feed.checked_at, now) : '');
    const key = JSON.stringify([feeds, [...names], playTitle, target, ages]);
    if (key === partnersKey) return;
    partnersKey = key;
    let focused = '';
    for (const [focusKey, element] of partnerFocus) if (element === document.activeElement) focused = focusKey;
    const list = document.createDocumentFragment(), detailsByRoom = new Map(), focusable = new Map();
    const playerCount = n => n + (n === 1 ? ' player' : ' players');
    const roomPlayers = room => room.current ?? room.members?.length ?? 0;
    for (const [i, feed] of feeds.entries()) {
      const stale = feed.status === 'out_of_date';
      const status = stale ? '◐ Out of date · ' + ages[i] : feed.status === 'unavailable' ? '✕ Not available' : statusWord(feed.status);
      const section = node('section', undefined, 'watched-server');
      const heading = node('div', undefined, 'actions');
      heading.append(node('h3', feed.name, 'break'), node('span', status, stale ? 'tone-warn' : statusTone(feed.status)));
      section.append(heading);
      if (feed.status === 'reachable' || stale) {
        const rooms = feed.rooms || [];
        const gameCount = rooms.length + (rooms.length === 1 ? ' game' : ' games');
        section.append(node('p', gameCount + ' being played, ' + playerCount(feed.clients)));
        // Only rooms with players count, and never for the server that already is the Play target.
        const isTarget = (feed.server || '') === target[0] && (feed.status_url || '') === target[1];
        const matching = isTarget ? [] : rooms.filter(room => roomPlayers(room) > 0 && titleKey(room.title) && (titleKey(room.title) === playTitle || names.has(titleKey(room.title))));
        if (matching.length) {
          const count = matching.reduce((total, room) => total + roomPlayers(room), 0);
          const hint = node('div', undefined, 'actions'), play = serverButton('Play there', feed, useServer);
          play.setAttribute('aria-label', 'Play there: ' + clean(feed.name));
          focusable.set(JSON.stringify(['play', feed.server, feed.status_url]), play);
          hint.append(node('span', 'Also ' + playerCount(count) + ' on ' + feed.name + '.', 'break'), play);
          section.append(hint);
        }
        const rows = node('ul', undefined, stale ? 'watched-rooms watched-rooms-stale' : 'watched-rooms');
        for (const room of rooms) {
          const row = node('li'), label = names.get(titleKey(room.title)) || room.label;
          const game = label && label !== room.title ? node('span', label) : node('small', room.title || 'Unknown game', 'muted');
          const info = node('div', undefined, 'watched-room-info');
          info.append(game, node('span', roomPlayers(room) + ' of ' + room.max + ' players'));
          if (buildWords(room.compat_key)) info.append(node('span', buildWords(room.compat_key).slice(3), 'muted'));
          if (room.age) info.append(node('span', room.age, 'muted'));
          row.append(info);
          if (room.members?.length) {
            const details = node('details'), roomKey = JSON.stringify([feed.server, feed.status_url, room.id]), summary = node('summary', 'Members');
            details.open = partnerDetails.get(roomKey)?.open === true;
            details.append(summary, memberList('p', room, 'break'));
            detailsByRoom.set(roomKey, details);
            focusable.set(roomKey, summary);
            row.append(details);
          }
          rows.append(row);
        }
        if (rooms.length) section.append(rows);
        if (feed.more) section.append(node('p', 'and more', 'muted'));
      }
      list.append(section);
    }
    partnerDetails = detailsByRoom;
    partnerFocus = focusable;
    $('watched-servers-list').replaceChildren(list);
    if (focused && focusable.has(focused)) focusable.get(focused).focus();
  }
  function renderPlay() {
    const p = state.play, key = JSON.stringify(p); if (key === playKey) return; playKey = key;
    const label = p.status === 'reachable' ? 'Reachable' : p.status === 'unavailable' ? 'Unavailable' : 'Not checked';
    text('play-badge', label); text('overview-play-tag', statusWord(p.status)); $('overview-play-tag').className = ('tag ' + statusTone(p.status)).trim();
    const ping = p.status === 'reachable' ? pingWord(p.round_trip_ms) : '';
    text('overview-play-note', p.checked_at ? 'Checked ' + stamp(p.checked_at) + (ping ? ' · Ping ' + ping : '') : 'Check explicitly when you are ready.');
    text('play-check-time', p.checked_at ? 'Checked ' + stamp(p.checked_at) + (ping ? ' · Ping ' + ping : '') : 'Nothing contacted yet.');
    text('play-message', p.message || 'This is a snapshot check. Your game connects directly.');
    const notice = noticeLine(p.notice, Date.now()); text('play-server-notice', notice); show('play-server-notice', !!notice);
    text('overview-now-playing', nowPlayingLine(p));
    renderRooms();
    const hints = failureHints(p), list = $('play-hints-list'); list.replaceChildren(...hints.map(h => node('li', h))); show('play-hints', hints.length > 0);
    const target = $('play-copy-text'); if (target.value !== clean(p.address)) target.value = clean(p.address); text('play-copy-note', ''); show('play-copy', !!p.address);
    tableRows('boards-body', p.boards, 4, 'No leaderboard snapshot available.', b => [b.title + ' / ' + b.id, b.entries, b.leader ? displayName(b.leader) : '—', b.best || '—']);
  }
  // The address list is asked for once per running host and page visit, and again only when the person presses Refresh addresses.
  // It is never polled, and a failed read is kept (not retried) until the person asks again.
  let invite = null, inviteKey = '', inviteBusy = false, inviteShown = '';
  async function loadInvite(key) {
    inviteBusy = true; inviteKey = key;
    try { const result = await api.post('/api/host/invite'); if (inviteKey === key && !stopped) invite = result; }
    catch (error) { if (inviteKey === key && !stopped) invite = {failed: true}; }
    finally { inviteBusy = false; }
    renderInvite();
  }
  function renderInvite() {
    if (!state) return;
    const running = !!state.host.running && hosting(state.settings.mode);
    show('host-invite', running);
    if (!running) { invite = null; inviteKey = ''; inviteShown = ''; return; }
    const key = inviteWanted(state, currentPage);
    if (key && key !== inviteKey && !inviteBusy && authenticated && !stopped) { invite = null; loadInvite(key); }
    const shown = JSON.stringify([state.host.address, invite, inviteBusy]);
    if (shown === inviteShown) return; inviteShown = shown;
    const loopback = inviteLoopbackOnly(state, invite), ok = invite && !invite.failed;
    text('host-invite-bind', 'Listening on ' + (ok ? invite.bind : state.host.address) + ' (as configured).');
    text('host-invite-warning', loopback ? INVITE_LOOPBACK_WARNING : '');
    const list = $('host-invite-list'), rows = ok ? invite.addresses || [] : [];
    list.replaceChildren(...rows.map(a => {
      const info = inviteKind(a.kind), li = node('li', undefined, 'invite-row'), code = node('code', a.address, 'break'), button = node('button', 'Copy');
      button.type = 'button'; button.dataset.inviteCopy = a.address; button.setAttribute('aria-label', 'Copy ' + a.address);
      li.append(code, node('span', info.label, 'tag'), node('span', info.note, 'muted'), button); return li;
    }));
    let note = '';
    if (!invite || inviteBusy) note = 'Looking at this computer\u2019s network interfaces.';
    else if (invite.failed) note = 'The address list could not be read. Press Refresh addresses to try again.';
    else if (invite.list_failed) note = 'This computer\u2019s network interfaces could not be read, so no addresses are listed.';
    else if (!rows.length) note = 'No other addresses were found for this computer.';
    else note = (invite.all_interfaces ? 'The host listens on every network interface, so these are this computer\u2019s addresses. ' : '') + 'This list is a guess made from this computer\u2019s network interfaces' + (invite.truncated ? ' (only the first ' + rows.length + ' are shown)' : '') + '. The app asks nothing outside this computer, so it cannot tell which address friends should use.';
    text('host-invite-list-note', note);
    $('host-invite-refresh').setAttribute('aria-disabled', String(inviteBusy));
  }
  // The host status is read only when the person presses Refresh status: never on load, never polled. It is dropped
  // when the host stops or restarts, so a number from an earlier run is never shown beside a new one.
  let hostStatus = null, hostStatusKey = '', hostStatusBusy = false, hostStatusShown = '';
  async function loadHostStatus(key) {
    hostStatusBusy = true; hostStatusKey = key; hostStatus = null; renderHostStatus();
    try { const result = await api.post('/api/host/status'); if (hostStatusKey === key && !stopped) hostStatus = result; }
    catch (error) { if (hostStatusKey === key && !stopped) hostStatus = {error: 'The status could not be read. Press Refresh status to try again.'}; }
    finally { hostStatusBusy = false; }
    renderHostStatus();
  }
  function renderHostStatus() {
    if (!state) return;
    const key = hosting(state.settings.mode) ? statusKey(state) : '';
    show('host-status', !!key);
    if (!key) { hostStatus = null; hostStatusKey = ''; hostStatusShown = ''; return; }
    if (key !== hostStatusKey && !hostStatusBusy) { hostStatus = null; hostStatusKey = key; }
    const shown = JSON.stringify([key, hostStatus, hostStatusBusy]);
    if (shown === hostStatusShown) return; hostStatusShown = shown;
    const list = $('host-status-list'), ok = hostStatus && !hostStatus.error;
    list.replaceChildren(...(ok ? statusRows(hostStatus) : []).flatMap(([name, value]) => [node('dt', name), node('dd', value, value === NOT_REPORTED ? 'muted' : undefined)]));
    let note = 'Nothing has been read yet. Press Refresh status to ask your host how it is doing.';
    if (hostStatusBusy) note = 'Reading the host\u2019s status.';
    else if (hostStatus && hostStatus.error) note = hostStatus.error;
    else if (ok) note = 'Read at ' + (Number.isFinite(hostStatus.read_at) ? new Date(hostStatus.read_at).toLocaleTimeString([], {hour12: false}) : 'an unknown time') + '. This is a snapshot from your own host, not a live view; press Refresh status to read it again.';
    const summary = ok ? statusSummary(hostStatus) : ''; text('host-status-summary', summary); show('host-status-summary', !!summary);
    text('host-status-note', note);
    $('host-status-refresh').setAttribute('aria-disabled', String(hostStatusBusy));
  }
  // The search runs only when the person presses the button and then confirms; it is never polled. The answer lives in the
  // app's memory (state.lan) and is dropped by any settings change, which also resets lanAsked here.
  async function findOnLan() {
    lanConfirming = false; lanSearching = true; lanMessage = ''; renderLan();
    const port = lanPortFrom($('play-server').value);
    try { const next = await api.post('/api/lan/find', port ? {port} : {}); lanAsked = true; return next; }
    catch (error) { if (error.status === 401) throw error; lanAsked = false; lanMessage = clean(error.message) || 'The search failed. Try again.'; return null; }
    finally { lanSearching = false; renderLan(); }
  }
  function renderLan() {
    if (!state) return;
    const rows = lanRows(state.lan), note = lanSearching ? 'Searching this network. This takes about two seconds.' : lanMessage || lanNote(lanAsked, rows.length);
    const key = JSON.stringify([rows, note, lanConfirming, lanSearching]); if (key === lanShown) return; lanShown = key;
    show('lan-confirm', lanConfirming); text('lan-status', note);
    $('lan-list').replaceChildren(...rows.map(r => {
      const li = node('li', undefined, 'invite-row'), code = node('code', r.address, 'break'), button = node('button', 'Use');
      button.type = 'button'; button.dataset.lanUse = r.address; button.setAttribute('aria-label', 'Use ' + r.address + ' as the game server');
      li.append(code, node('span', r.label, 'muted'), button); return li;
    }));
  }
  // The doctor runs only when the person presses its button; it is never polled or loaded with the state. Its answer
  // lives in the page's memory and is dropped when the saved game server changes.
  let doctor = null, doctorServer = '', doctorRunning = false, doctorShown = '';
  async function runDoctor() {
    const server = state.settings.server;
    doctorRunning = true; doctor = null; doctorServer = server; text('doctor-copy-note', ''); renderDoctor();
    try { const result = await api.post('/api/doctor', {title: $('play-title-id').value.trim()}); if (doctorServer === server && !stopped) doctor = result; }
    catch (error) { if (error.status === 401) throw error; doctor = {error: clean(error.message) || 'The doctor could not run. Try again.'}; }
    finally { doctorRunning = false; renderDoctor(); }
    return null;
  }
  function renderDoctor() {
    if (!state) return;
    const server = state.settings.server || '';
    if (!doctorRunning && doctor && doctorServer !== server) doctor = null;
    const key = JSON.stringify([server, doctor, doctorRunning]); if (key === doctorShown) return; doctorShown = key;
    text('doctor-status', doctorNote(doctor, doctorRunning, server));
    const steps = doctor && !doctor.error ? doctorSteps(doctor) : [];
    $('doctor-list').replaceChildren(...steps.map(s => {
      const [word, tone] = doctorWord(s.result), li = node('li', undefined, 'doctor-step'), head = node('div', undefined, 'doctor-head');
      head.append(node('span', word, ('tag ' + tone).trim()), node('strong', s.title));
      li.append(head, node('p', s.detail, 'muted'));
      if (s.advice.length) { const list = node('ul'); list.append(...s.advice.map(a => node('li', a))); li.append(node('p', 'What to try:', 'doctor-try'), list); }
      return li;
    }));
    const report = doctor && !doctor.error && typeof doctor.report === 'string' ? clean(doctor.report) : '';
    $('doctor-report').value = report; show('doctor-report-box', !!report);
    if (!report) text('doctor-copy-note', '');
  }
  const NEXT_STEP = {
    unchecked: 'Next: save a server and press Save & check server. It is not checked until you do.',
    reachable: 'Next: put this address in your game\'s own network setting. This app does not do that. A check is not a game session.',
    unavailable: 'Next: check the address and that the server is running, then check again.'
  };
  // Runs on every render, outside renderPlay's early return, so the age moves with each poll. There is no timer.
  function renderAge() {
    const p = state.play, s = state.settings, status = NEXT_STEP[p.status] ? p.status : 'unchecked';
    text('play-age', p.checked_at ? 'Checked ' + ageWords(p.checked_at, Date.now()) : 'Not checked yet');
    text('play-next', NEXT_STEP[status]);
    const noRooms = !s.status_url && !$('play-title-id').value.trim();
    const note = p.checked_at ? roomsNote(p) : noRooms ? 'Set a title ID or status URL to list rooms.' : '';
    text('play-rooms-note', note); show('play-rooms-note', !!note);
  }
  // Colours section. The boxes are a draft until Save colours; while they hold edits the page shows them at once
  // (the mode in use) and a poll leaves them alone.
  const COLOUR_VARS = ['--page', '--panel', '--hover', '--text', '--strong', '--muted', '--detail', '--accent', '--good', '--warn', '--bad', '--alert'];
  const lightQuery = typeof matchMedia === 'function' ? matchMedia('(prefers-color-scheme: light)') : null;
  let coloursDirty = false, coloursShown = '';
  function buildColourFields() {
    for (const mode of COLOUR_MODES) {
      const fields = $('colour-fields-' + mode);
      for (const slot of COLOUR_SLOTS) {
        const label = node('label', undefined, 'colour-field');
        const swatch = node('span', undefined, 'colour-swatch'); swatch.id = 'colour-swatch-' + mode + '-' + slot; swatch.setAttribute('aria-hidden', 'true');
        const input = document.createElement('input');
        Object.assign(input, {id: 'colour-' + mode + '-' + slot, maxLength: 7, spellcheck: false, autocomplete: 'off', placeholder: '#rrggbb'});
        // No pattern attribute: the browser would then refuse to save, while a bad box is meant to take its default.
        label.append(swatch, node('span', slot[0].toUpperCase() + slot.slice(1)), input); fields.append(label);
      }
    }
  }
  const colourDraft = mode => Object.fromEntries(COLOUR_SLOTS.map(slot => [slot, $('colour-' + mode + '-' + slot).value.trim()]));
  const colourMode = () => { const theme = state && state.settings.theme; return theme === 'light' || theme === 'system' && lightQuery && lightQuery.matches ? 'light' : 'dark'; };
  function applyColours() {
    if (!state || !state.colours) return;
    const mode = colourMode(), root = document.documentElement.style;
    const vars = colourVars(coloursDirty ? colourDraft(mode) : state.colours[mode], state.colours.defaults[mode]);
    for (const name of COLOUR_VARS) root.removeProperty(name);
    if (vars) for (const [name, value] of Object.entries(vars)) root.setProperty(name, value);
  }
  function renderColourPreview(mode) {
    const defaults = state.colours.defaults[mode], set = colourSet(colourDraft(mode), defaults), box = $('colour-preview-' + mode);
    for (const slot of COLOUR_SLOTS) { const swatch = $('colour-swatch-' + mode + '-' + slot); swatch.style.background = set[slot]; swatch.style.borderColor = set.text; }
    const sample = (ground) => {
      const part = node('div', undefined, 'colour-sample'); part.style.background = set[ground]; part.style.borderColor = set.muted;
      part.append(node('span', ground + ':', 'colour-sample-ground'));
      for (const slot of COLOUR_SLOTS.slice(2)) { const word = node('span', ' ' + slot); word.style.color = set[slot]; part.append(word); }
      part.firstChild.style.color = set.text;
      return part;
    };
    box.style.background = set.background;
    box.replaceChildren(sample('background'), sample('surface'));
  }
  function renderColourWarnings() {
    const list = $('colour-warnings'), items = [];
    for (const mode of COLOUR_MODES) for (const line of colourWarnings(colourDraft(mode), state.colours.defaults[mode])) items.push(node('li', (mode === 'dark' ? 'Dark: ' : 'Light: ') + line));
    if (!items.length) items.push(node('li', 'Every text colour has at least 4.5:1 contrast on its background and surface.', 'colour-ok'));
    list.replaceChildren(...items);
  }
  function fillColours(force = false) {
    if (!state || !state.colours) return;
    if (!coloursDirty || force) {
      for (const mode of COLOUR_MODES) for (const slot of COLOUR_SLOTS) $('colour-' + mode + '-' + slot).value = state.colours[mode][slot];
      if (force) coloursDirty = false;
    }
    text('colours-dirty', coloursDirty ? 'Unsaved colours' : 'Saved');
    // Redrawn only when a box changes, so the 4-second poll does not repeat the live warning list to a screen reader.
    const shown = JSON.stringify(COLOUR_MODES.map(colourDraft));
    if (shown !== coloursShown) { coloursShown = shown; for (const mode of COLOUR_MODES) renderColourPreview(mode); renderColourWarnings(); }
    applyColours();
  }
  function coloursEdited() { coloursDirty = true; fillColours(); }
  function renderSetup() {
    const showing = !!state.settings.mode && !state.settings.setup_done && !setupLeft;
    show('setup', showing); show('workspace', !!state.settings.mode && !showing);
    if (!showing) return;
    const steps = setupSteps(state), key = JSON.stringify(steps); if (key === setupKey) return; setupKey = key;
    const done = steps.filter(s => s.done).length, rows = document.createDocumentFragment();
    text('setup-count', done + ' of ' + steps.length + ' done'); text('setup-skip', done === steps.length ? 'Finish setup' : 'Skip setup');
    for (const [i, step] of steps.entries()) {
      const row = node('li', undefined, 'setup-step'), body = node('div'), go = node('button', step.button);
      body.append(node('strong', (step.done ? 'Done: ' : 'To do: ') + (i + 1) + '. ' + step.title), node('span', step.detail, 'muted'));
      go.type = 'button'; go.dataset.setupPage = step.page; go.addEventListener('click', () => { setupLeft = true; render(state); navigate(step.page); });
      row.append(body, go); rows.append(row);
    }
    $('setup-list').replaceChildren(rows);
  }
  const savedServers = () => state.servers || {entries: [], error: '', max: 64};
  const ref = e => ({server: e.server, status_url: e.status_url || ''});
  let editingServer = null;
  function serverFormBody({name, server, statusURL, watching}, replace) {
    const body = {name: name.trim(), server: server.trim(), status_url: statusURL.trim(), partner: watching};
    if (replace) body.replace = replace;
    return body;
  }
  function resetServerForm() {
    editingServer = null;
    $('servers-form').reset();
    show('servers-link-note', false);
    text('server-save', 'Add server');
    show('server-edit-cancel', false);
  }
  function editServer(e) {
    editingServer = ref(e);
    $('server-name').value = e.name;
    $('server-address').value = e.server;
    $('server-status-url').value = editingServer.status_url;
    $('server-watch-rooms').checked = e.partner === true;
    text('server-save', 'Save changes');
    show('server-edit-cancel', true);
    $('server-name').focus();
  }
  // Fills in the Add server form from a checked link offer and moves focus there. It saves and contacts nothing.
  function applyAddOffer(fields) {
    if (!state) return;
    if (fields.refused) { message(LINK_REFUSED); return; }
    if (!personal(state.settings.mode)) { message(addOfferElsewhere(fields)); return; }
    setupLeft = true; render(state); navigate('play', false);
    resetServerForm();
    $('server-name').value = fields.name;
    $('server-address').value = fields.server;
    $('server-status-url').value = '';
    $('server-watch-rooms').checked = false;
    text('server-save', 'Add server');
    show('server-edit-cancel', true);
    text('servers-link-note', addOfferNote(fields)); show('servers-link-note', true);
    $('server-name').focus();
  }
  // Preselects Play from a checked join link: the Game server box (with the saved server's status URL when the address is
  // saved), the title communication ID and the rooms filter. It saves, checks and contacts nothing, and starts no game; the
  // person presses Save & check server. An address that is not saved is offered to the Add server form, never saved here.
  // The room to show is kept apart from the typed filter, as linkedRoom, and matches one room ID exactly.
  let joinOffer = null, joinSavedAtLink = false, linkedRoom = '', joinAt = 0, joinTitleBefore = '';
  const joinSaved = fields => (savedServers().entries || []).find(e => e.server === fields.server) || null;
  function applyJoinOffer(fields) {
    if (!state) return;
    if (!personal(state.settings.mode)) { message(joinOfferElsewhere(fields)); return; }
    setupLeft = true; render(state); navigate('play', false);
    const saved = joinSaved(fields);
    $('play-server').value = fields.server; $('play-status-url').value = saved ? saved.status_url || '' : ''; playDirty = true; syncPicked();
    if (!joinOffer) joinTitleBefore = $('play-title-id').value;
    $('play-title-id').value = fields.title; $('play-filters').open = true;
    joinOffer = fields; joinSavedAtLink = !!saved; linkedRoom = fields.room; joinAt = Date.now();
    renderRooms(); renderPartners(); controls();
    $('play-join-room').value = fields.room; text('play-join-copy-note', '');
    renderJoin();
    $('play-join-title').focus();
  }
  // Rewritten from the current state on every refresh, so the panel follows a Save & check or an Add server.
  function renderJoin() {
    show('play-join', !!joinOffer); if (!joinOffer) return;
    const saved = joinSaved(joinOffer), target = !playDirty && state.settings.server === joinOffer.server;
    const entries = (state.games && state.games.entries) || [], game = entries.find(g => g.title_id === joinOffer.title && g.server === joinOffer.server) || null;
    text('play-join-note', joinOfferNote(joinOffer, saved, target || (!!saved && !joinSavedAtLink), target)); text('play-join-launch', joinLaunchNote(joinOffer, game, joinPlayGames(joinOffer, entries).length > 0));
    show('play-join-add', !saved);
    renderJoinPlay();
  }
  function clearLinkedRoom() { linkedRoom = ''; renderRooms(); }
  // Dismiss puts the Play boxes back to the saved server and status URL, and the title box back to what it held before the
  // link, so no press of Enter afterwards saves or contacts the link's server once its panel is gone.
  function dismissJoin() {
    joinOffer = null; linkedRoom = ''; renderJoinPlay();
    $('play-server').value = state.settings.server || ''; $('play-status-url').value = state.settings.status_url || ''; $('play-title-id').value = joinTitleBefore;
    playDirty = false; syncPicked(); renderRooms(); renderPartners(); renderJoin(); controls();
    const title = $('play-title'); title.tabIndex = -1; title.focus();
  }
  function serverStatus(c) { return node('span', statusWord(c.status), statusTone(c.status)); }
  function serverPing(c) { const word = c.status === 'reachable' ? pingWord(c.round_trip_ms) : ''; return word ? node('span', word, pingTone(c.round_trip_ms)) : '—'; }
  // The words shown after Copy address: what was copied, or how to copy by hand when the browser refused.
  function copyAddressNote(result, address) { return result === 'copied' ? address + ' copied.' : 'Copying was blocked here. The address is selected: press Ctrl+C (Cmd+C on a Mac) to copy it.'; }
  function copyAddressLabel(name) { return 'Copy address of ' + clean(name); }
  function copyNote(value) { text('servers-copy-note', value); show('servers-copy-note', !!value); }
  // Copies only the game server address. Nothing is contacted or saved, and the page is not marked as edited.
  function copyButton(entry, target) {
    const b = node('button', 'Copy address'); b.type = 'button'; b.setAttribute('aria-label', copyAddressLabel(entry.name));
    b.addEventListener('click', async () => {
      const result = await copyText(entry.server, navigator.clipboard);
      if (result !== 'copied') { const selection = getSelection(), range = document.createRange(); range.selectNodeContents(target); selection.removeAllRanges(); selection.addRange(range); }
      copyNote(copyAddressNote(result, entry.server));
    });
    return b;
  }
  function serverButton(label, entry, run) { const b = node('button', label); b.type = 'button'; b.dataset.mutates = ''; b.addEventListener('click', () => action(() => run(entry), null)); return b; }
  // One line per server: the sparkline (named in words for screen readers), the plain line and how long ago the newest check ran.
  function serverHistory(h) {
    if (!historyCount(h)) return '—';
    const cell = node('span', undefined, 'history'), spark = node('span', historySpark(h), 'spark');
    spark.setAttribute('role', 'img'); spark.setAttribute('aria-label', historySparkLabel(h));
    const age = node('span', historyAge(h, Date.now()), 'muted'); age.dataset.historyAt = String(h.last_at || 0);
    cell.append(spark, ' ', node('span', historyLine(h)), node('br'), age); return cell;
  }
  // Runs on every render, so the age moves with each poll without rebuilding the table. There is no timer.
  function renderHistoryAges() {
    const now = Date.now();
    for (const span of $('servers-body').querySelectorAll('[data-history-at]')) { const next = historyAge({last_at: Number(span.dataset.historyAt)}, now); if (span.textContent !== next) span.textContent = next; }
  }
  function renderHistoryConfirm() { show('servers-history-confirm', historyConfirming); }
  function renderServers() {
    const list = savedServers(), key = JSON.stringify(list); if (key === serversKey) return; serversKey = key; copyNote('');
    text('servers-count', list.entries.length + ' of ' + list.max); text('servers-error', list.error); show('servers-error', !!list.error);
    text('servers-history-note', list.history_error || ''); show('servers-history-note', !!list.history_error);
    tableRows('servers-body', list.entries, 8, 'No saved servers yet. Add one above.', e => {
      const name = node('span', e.name), address = node('span'), addressText = node('span', e.server); address.append(addressText); if (e.status_url) { address.append(node('br'), node('span', e.status_url, 'muted')); }
      if (e.local) { name.append(' ', node('span', 'local network address', 'tag')); }
      if (e.partner) { name.append(node('br'), node('span', 'Watching rooms')); }
      const buttons = node('span', undefined, 'actions');
      const edit = serverButton('Edit', e, editServer); edit.setAttribute('aria-label', 'Edit ' + clean(e.name));
      buttons.append(copyButton(e, addressText), serverButton('Check', e, checkServer), serverButton('Use', e, useServer), edit, serverButton('Remove', e, removeServer));
      if (historyCount(e.history)) { const clear = serverButton('Clear', e, clearServerHistory); clear.setAttribute('aria-label', 'Clear check history of ' + clean(e.name)); buttons.append(clear); }
      return [name, address, serverStatus(e.check), e.check.status === 'unavailable' || e.check.status === 'reachable' ? stamp(e.check.checked_at) : 'Never', serverPing(e.check), e.check.status === 'reachable' && !e.check.no_room_list ? String(e.check.rooms) : '—', serverHistory(e.history), buttons];
    });
    controls();
  }
  // The Play page's saved-server picker. Options are rebuilt only when the entries' names or addresses change (a check result does not),
  // so a poll never closes an open list or moves focus. Choosing an entry only fills the two fields; nothing is contacted.
  let pickerKey = '', pickerEntries = [];
  const sameTarget = (e, server, statusURL) => e.server === server && (e.status_url || '') === statusURL;
  // Show the entry whose address and status URL are in the fields, or the prompt when none matches (typed, edited or removed since).
  function syncPicked() {
    const select = $('play-saved-select'), server = $('play-server').value, statusURL = $('play-status-url').value;
    const index = pickerEntries.findIndex(e => sameTarget(e, server, statusURL)), value = index >= 0 ? String(index) : '';
    if (select.value !== value) select.value = value;
    if (index < 0) text('play-saved-note', '');
  }
  function renderPicker() {
    const list = savedServers(), entries = (list.entries || []).slice(0, list.max || 64);
    show('play-saved-pick', entries.length > 0); show('play-saved-empty', entries.length === 0 && !list.error);
    const key = JSON.stringify(entries.map(e => [e.name, e.server, e.status_url || '', !!e.local]));
    if (key === pickerKey) return; pickerKey = key;
    const select = $('play-saved-select'), chosen = select.value === '' ? null : pickerEntries[Number(select.value)];
    pickerEntries = entries;
    const fragment = document.createDocumentFragment(), prompt = node('option', 'Choose a saved server'); prompt.value = ''; fragment.append(prompt);
    for (const [i, e] of entries.entries()) { const option = node('option', e.name + ' · ' + e.server + (e.local ? ' · local network address' : '')); option.value = String(i); fragment.append(option); }
    select.replaceChildren(fragment);
    const kept = chosen ? entries.findIndex(e => sameTarget(e, chosen.server, chosen.status_url || '')) : -1;
    select.value = kept >= 0 ? String(kept) : '';
    syncPicked();
  }
  // Games: a name, a saved server, an optional online ID and an optional program. Use fills the Play target and the online
  // ID; nothing is contacted. Play asks the app to start the saved program; the page itself never starts anything.
  const savedGames = () => state.games || {entries: [], error: '', max: 64};
  let editingGame = null;
  const MAX_GAME_ARGS = 32;
  function argBox(value) {
    const input = node('input'); input.className = 'game-arg'; input.maxLength = 1024; input.autocomplete = 'off'; input.value = value; input.setAttribute('aria-label', 'Argument');
    return input;
  }
  function setArgBoxes(values) { $('game-args').replaceChildren(...values.map(argBox)); show('game-args-none', !values.length); }
  const argValues = () => [...$('game-args').querySelectorAll('input.game-arg')].map(input => input.value);
  function resetGameForm() {
    editingGame = null; $('games-form').reset(); setArgBoxes([]);
    text('game-save', 'Add game'); show('game-edit-cancel', false);
  }
  function editGame(e) {
    editingGame = e.name;
    const entries = savedServers().entries || [], index = entries.findIndex(s => s.server === e.server && (s.status_url || '') === (e.status_url || ''));
    $('game-name').value = e.name; $('game-server').value = index >= 0 ? String(index) : ''; $('game-player').value = e.player_name || ''; $('game-title-id').value = e.title_id || '';
    $('game-program').value = e.program || ''; setArgBoxes(Array.isArray(e.args) ? e.args : []); $('game-allow-shared').checked = e.allow_shared === true;
    text('game-save', 'Save changes'); show('game-edit-cancel', true); $('game-name').focus();
    return null;
  }
  // Play from the Games table: the game's own saved server and title ID, no room. The app shows the full program path and
  // asks once before it first starts a program, and again after the path or the file changes.
  async function playGame(e, values = {server: e.server, title: e.title_id || '', room: ''}, link = false) {
    const body = playBody(e, values, link);
    let next = await api.post('/api/games/play', body);
    if (next && typeof next.confirm === 'string' && next.confirm) {
      if (!await confirm('Start this program?', playConfirmText(e.name, next.program, next.args, next.allow_shared === true), 'Start it')) return null;
      next = await api.post('/api/games/play', {...body, confirm: next.confirm});
      if (next && next.confirm) throw new Error('The program file changed while you were asked. Press Play again.');
    }
    message('Started ' + e.name + '. ' + playStarts(e, values));
    return next;
  }
  function gameButton(label, entry, run) { const b = node('button', label); b.type = 'button'; b.dataset.mutates = ''; b.addEventListener('click', () => action(() => run(entry), null)); return b; }
  function renderGames() {
    const list = savedGames(), key = JSON.stringify(list); if (key === gamesKey) return; gamesKey = key;
    text('games-count', list.entries.length + ' of ' + list.max); text('games-error', list.error); show('games-error', !!list.error);
    tableRows('games-body', list.entries, 4, 'No games yet. Add one above.', e => {
      const name = node('span', e.name), server = node('span', e.server_name || 'Server removed from your saved servers');
      if (e.title_id) name.append(node('br'), node('small', e.title_id, 'muted'));
      if (e.program) name.append(node('br'), node('small', 'Starts ' + e.program + (e.allow_shared ? ' (other users may be able to change it)' : ''), 'muted'));
      if (e.server_name) { server.append(node('br'), node('span', e.server, 'muted')); }
      const buttons = node('span', undefined, 'actions');
      if (e.program) { const play = gameButton('Play', e, playGame); play.setAttribute('aria-label', 'Play ' + clean(e.name)); buttons.append(play); }
      const edit = gameButton('Edit', e, editGame); edit.setAttribute('aria-label', 'Edit ' + clean(e.name));
      buttons.append(gameButton('Use', e, useGame), edit, gameButton('Remove', e, removeGame));
      return [name, server, e.player_name || 'App setting', buttons];
    });
    controls();
  }
  // The server drop-down of the add form: rebuilt only when the saved servers' names or addresses change.
  function renderGameServers() {
    const list = savedServers(), entries = (list.entries || []).slice(0, list.max || 64), key = JSON.stringify(entries.map(e => [e.name, e.server, e.status_url || '']));
    if (key === gameServerKey) return; gameServerKey = key;
    const select = $('game-server'), chosen = select.value, fragment = document.createDocumentFragment(), prompt = node('option', 'Choose a saved server'); prompt.value = ''; fragment.append(prompt);
    for (const [i, e] of entries.entries()) { const option = node('option', e.name + ' \u00b7 ' + e.server); option.value = String(i); fragment.append(option); }
    select.replaceChildren(fragment); select.value = chosen !== '' && Number(chosen) < entries.length ? chosen : '';
  }
  async function useGame(e) {
    if ((playDirty || settingsDirty) && !await confirm('Replace your unsaved edits?', 'Using ' + e.name + ' replaces the Play server, the status URL and possibly your online ID you are editing.', 'Use this game')) return null;
    const next = await api.post('/api/games/use', {name: e.name}); settingsDirty = playDirty = false; lanAsked = false; lanMessage = '';
    const line = gameLine(e.server, e.player_name || (next.settings && next.settings.name) || '');
    $('games-line').value = line; show('games-line-box', !!line);
    text('games-line-note', line ? '' : 'This server address has characters the app will not put in a command line. Set the address in your game yourself.'); message('Play target is now ' + e.name + (e.player_name ? ' with online ID ' + e.player_name : '') + '. Nothing was contacted. Press Save & check server when you are ready.'); return next;
  }
  // The Play part of the join-link panel: shown when a saved game has the link's title ID and a program. Several such
  // games: the person chooses one, and the one last started for this title is chosen first. It states in full what Play
  // starts, or why it cannot.
  function renderJoinPlay() {
    const choices = joinOffer ? joinPlayGames(joinOffer, savedGames().entries) : [];
    show('play-join-start', choices.length > 0); if (!choices.length) return;
    const select = $('play-join-game'), key = JSON.stringify(choices.map(g => g.name)), chosen = select.value;
    if (select.dataset.key !== key) {
      const fragment = document.createDocumentFragment();
      for (const g of choices) { const option = node('option', g.name); option.value = g.name; fragment.append(option); }
      select.replaceChildren(fragment); select.dataset.key = key;
      select.value = joinPlayChoice(choices, chosen, savedGames().last_used, joinOffer.title);
    }
    const game = choices.find(g => g.name === select.value) || choices[0], problem = joinPlayProblem(joinOffer, joinSaved(joinOffer));
    text('play-join-starts', problem || playStarts(game, joinOffer)); show('play-join-play', !problem);
    // A page that opened the link may have put this tab in front of the mouse: Play waits a moment before it takes a click.
    const wait = joinPlayWait(joinAt, Date.now()), button = $('play-join-play');
    button.disabled = wait > 0; // action() itself ignores a click while another action runs
    if (wait > 0) setTimeout(renderJoinPlay, wait);
  }
  async function removeGame(e) {
    if (!await confirm('Remove this game?', e.name + ' is removed from your list. Your saved servers and settings are not changed.', 'Remove')) return null;
    return api.post('/api/games/remove', {name: e.name});
  }
  async function clearServerHistory(e) { const next = await api.post('/api/servers/clear-history', ref(e)); message('Cleared the check history of ' + e.name + '. The server stays in your list.'); return next; }
  async function clearAllHistory() { const next = await api.post('/api/servers/clear-history', {all: true}); message('Check history cleared. Your saved servers stay.'); return next; }
  async function checkServer(e) { const next = await api.post('/api/servers/check', ref(e)); message('Checked ' + e.name + '.'); return next; }
  async function useServer(e) {
    if ((playDirty || settingsDirty) && !await confirm('Replace your unsaved edits?', 'Using ' + e.name + ' replaces the Play server and status URL you are editing.', 'Use this server')) return null;
    const next = await api.post('/api/servers/use', ref(e)); settingsDirty = playDirty = false; lanAsked = false; lanMessage = '';
    message('Play target is now ' + e.name + '. Press Save & check server when you are ready to contact it.'); return next;
  }
  async function removeServer(e) {
    if (!await confirm('Remove this server?', e.name + ' (' + e.server + ') is removed from your list. Nothing else changes.', 'Remove')) return null;
    copyNote('');
    return api.post('/api/servers/remove', ref(e));
  }
  async function checkAllServers() {
    const entries = savedServers().entries; if (!entries.length) { message('Add a server first.'); return null; }
    const local = entries.filter(e => e.local).length, seconds = Math.ceil(entries.length / 4) * 5;
    const detail = 'This contacts all ' + entries.length + ' saved servers, 4 at a time, waiting up to 5 seconds for each; it can take up to ' + seconds + ' seconds.' + (local ? ' ' + local + ' of them ' + (local === 1 ? 'is' : 'are') + ' on a local network address.' : '');
    if (!await confirm('Check all saved servers?', detail, 'Check all')) return null;
    const next = await api.post('/api/servers/check-all'); message('Checked ' + entries.length + ' saved servers.'); return next;
  }
  async function importServers() {
    const input = $('servers-import-file'), file = input.files[0];
    try {
      if (!file) return null;
      if (file.size > 64 * 1024) throw new Error('Choose a saved servers file of at most 64 KiB.');
      const body = {file: await file.text()}, found = await api.post('/api/servers/preview', body);
      if (!found.add) { message('Nothing new: all ' + found.total + ' servers in that file are already in your list, or the list is full.'); return null; }
      const detail = 'The file lists ' + found.total + ' servers. ' + found.add + ' will be added and ' + found.skip + ' skipped because they are already in your list or it is full. Nothing is contacted until you press Check.';
      if (!await confirm('Import ' + found.add + ' servers?', detail, 'Import')) return null;
      const next = await api.post('/api/servers/import', body); message('Imported ' + found.add + ' servers. They are not checked yet.'); return next;
    } finally { input.value = ''; }
  }
  async function exportServers() {
    const file = await api.post('/api/servers/export'), url = URL.createObjectURL(new Blob([JSON.stringify(file, null, 2) + '\n'], {type: 'application/json'})), link = node('a');
    link.href = url; link.download = 're-psn-servers.json'; document.body.append(link); link.click(); link.remove(); setTimeout(() => URL.revokeObjectURL(url), 1000);
    message('Server list downloaded. It holds names and addresses only.'); return null;
  }
  function renderTrophies(force = false) {
    const titles = state.profile && state.profile.titles || [], key = JSON.stringify(titles);
    if (!force && key === trophiesKey) return; trophiesKey = key;
    const selection = $('trophy-title').value, fragment = document.createDocumentFragment();
    for (const t of titles) { const option = node('option', t.catalog.name + ' · ' + t.catalog.title_id); option.value = t.catalog.title_id; fragment.append(option); }
    $('trophy-title').replaceChildren(fragment); if (titles.some(t => t.catalog.title_id === selection)) $('trophy-title').value = selection;
    const title = titles.find(t => t.catalog.title_id === $('trophy-title').value), unlocks = new Map((title && title.unlocks || []).map(u => [u.trophy_id, u]));
    tableRows('trophies-body', title && title.catalog.trophies, 3, 'No catalog yet. Approve a developer catalog below.', t => { const name = node('span', t.name, 'trophy-name'); if (t.description) name.append(node('span', t.description, 'trophy-description')); const u = unlocks.get(t.id); return [name, t.grade, u && u.unlocked ? 'Reported ' + stamp(u.unlocked_at) : 'Locked']; });
    const count = titles.reduce((n, t) => n + (t.unlocks || []).length, 0);
    text('overview-trophies', count + ' reported'); text('trophy-total', count + ' reported across ' + titles.length + ' titles'); text('nav-trophies', titles.length);
  }
  function renderFriends() {
    const relay = selectedRelay(state), key = JSON.stringify([state.settings.social_origin, relay, !!state.profile]); if (key === friendsKey) return; friendsKey = key;
    text('friend-origin', state.settings.social_origin || relay && relay.origin || 'No friend relay selected');
    text('friend-freshness', relay ? 'Cached authenticated snapshot · ' + stamp(relay.fetched_at) + '. Refresh to check changes; online presence is not provided.' : 'No authenticated snapshot yet. Register or refresh explicitly.');
    const s = relay && relay.state || {}, count = (s.friends || []).length;
    text('overview-friends', relay ? count + ' accepted friends' : 'No snapshot yet'); text('nav-friends', count);
    const focused = document.activeElement, peer = focused && focused.dataset.peer, oldAction = focused && focused.dataset.friendAction;
    const fragment = document.createDocumentFragment();
    for (const [kind, heading, entries, buttons] of [
      ['incoming', 'Incoming requests', s.incoming || [], [['accept', 'Accept'], ['decline', 'Decline'], ['block', 'Block']]],
      ['friends', 'Friends', s.friends || [], [['remove', 'Remove'], ['block', 'Block']]],
      ['outgoing', 'Sent requests', s.outgoing || [], [['cancel', 'Cancel request']]],
      ['blocked', 'Blocked', (s.blocked || []).map(id => ({account_id: id, label: ''})), [['unblock', 'Unblock']]]
    ]) {
      const group = node('section', undefined, 'friend-group'); group.setAttribute('aria-label', heading); group.append(node('h2', heading + ' · ' + entries.length));
      if (!entries.length) group.append(node('p', 'No ' + (kind === 'friends' ? 'accepted friends' : kind === 'blocked' ? 'blocked accounts' : 'requests') + '.', 'empty'));
      for (const contact of entries) { const item = node('div', undefined, 'friend-item'); item.append(node('strong', contact.label || 'Public account'), node('span', contact.account_id, 'friend-id')); const actions = node('div', undefined, 'actions');
        for (const [name, label] of buttons) { const button = node('button', label); button.type = 'button'; button.dataset.peer = contact.account_id; button.dataset.friendAction = name; button.dataset.mutates = ''; button.addEventListener('click', () => friendAction(name, contact.account_id)); actions.append(button); }
        item.append(actions); group.append(item);
      }
      fragment.append(group);
    }
    $('friend-groups').replaceChildren(fragment);
    if (peer) { const candidates = [...$('friend-groups').querySelectorAll('button')].filter(b => b.dataset.peer === peer); const match = candidates.find(b => b.dataset.friendAction === oldAction) || candidates[0]; if (match) match.focus(); }
  }
  function render(next) {
    if (!next || !next.settings || !next.host || !next.play || !next.grant) throw new Error('Invalid local app response.');
    state = next; const mode = state.settings.mode;
    document.documentElement.dataset.theme = ['dark', 'light', 'system'].includes(state.settings.theme) ? state.settings.theme : 'dark';
    text('version', 'v' + state.version + ' · optional client'); text('footer-version', state.version);
    show('welcome', !mode); renderSetup();
    for (const e of document.querySelectorAll('[data-personal]')) e.hidden = !personal(mode);
    for (const e of document.querySelectorAll('[data-host]')) e.hidden = !hosting(mode);
    for (const b of document.querySelectorAll('[data-role]')) b.setAttribute('aria-pressed', String(b.dataset.role === mode));
    text('workspace-label', mode === 'both' ? 'Player + operator workspace' : mode === 'host' ? 'Operator workspace' : 'Player workspace'); text('workspace-badge', mode === 'both' ? 'Both' : mode === 'host' ? 'Host' : 'Play / connect');
    text('activity-play', 'Play · ' + (state.play.status === 'reachable' ? 'checked / reachable' : state.play.status === 'unavailable' ? 'last check unavailable' : 'not checked'));
    text('activity-host', 'Host · ' + (state.host.running ? 'running on ' + state.host.address : 'stopped'));
    text('activity-grant', 'Trophies · ' + (state.grant.active ? 'reporting enabled for ' + state.grant.title_id : 'local service off'));
    text('overview-target', state.settings.server || 'No server selected');
    text('overview-host-tag', hostWord(state.host.running)); $('overview-host-tag').className = state.host.running ? 'tag tone-good' : 'tag'; text('overview-host-address', state.host.address || state.settings.host_address || 'Not configured');
    text('overview-host-note', state.host.message || 'No owned server is running.'); text('host-message', state.host.message || 'No host is running.');
    text('host-badge', state.host.running ? 'Running' : state.host.available ? 'Not running' : 'Unavailable'); text('host-address', state.host.address || state.settings.host_address || 'Not configured'); text('host-started', state.host.started_at ? stamp(state.host.started_at) : '—');
    const profile = state.profile;
    for (const e of document.querySelectorAll('[data-needs-profile]')) e.hidden = !!profile;
    show('profile-details', !!profile); show('profile-create-form', !profile);
    text('profile-label', profile ? profile.label : 'Local profile'); $('profile-id').value = profile ? profile.account_id : '';
    text('profile-error', state.profile_error || ''); text('restore-note', profile ? 'A profile already exists here. Restore into a new private profile location using the CLI; this interface never replaces it.' : 'Restore into this new, empty profile. Remote registration and friendships are fetched from each relay after authentication.');
    text('grant-message', state.grant.message || (state.grant.active ? 'Game reporting is enabled. Keep this app running; revoke it when finished.' : 'Local game reporting is off.')); show('grant-path', state.grant.active && !!state.grant.path); text('grant-path', state.grant.active ? 'Private descriptor: ' + state.grant.path : '');
    fillSettings(); fillColours(); renderPlay(); renderAge(); renderPartners(); renderServers(); renderPicker(); renderHistoryAges(); renderHistoryConfirm(); renderGames(); renderGameServers(); renderLan(); renderDoctor(); renderJoin(); renderTrophies(); renderFriends(); navigate(currentPage, false); controls();
    text('bridge-state', 'Private app session · local state updated'); text('bridge-time', new Date().toLocaleTimeString());
  }
  async function readState(initial = false) {
    if (reading || busy || !authenticated || stopped) return;
    reading = true; controls();
    const generation = generations.capture();
    try { const next = await api.state(); if (generations.current(generation) && !stopped) render(next); }
    catch (error) { if (generations.current(generation) && !stopped) { fail(error); if (!initial) text('bridge-state', 'Local refresh failed · previous view retained'); } }
    finally { reading = false; controls(); }
  }
  function friendAction(name, id = '') {
    return action(async () => { if (name === 'register' && !await confirm('Register on this friend relay?', 'This shares your public identity with ' + state.settings.social_origin + '. Reusing it makes your registrations linkable across relays. It does not publish trophies or create a provider badge.', 'Register identity')) return null; return api.post('/api/friends', {action: name, id}); }, 'Friend relay action completed. The list is a cached snapshot.');
  }
  function submit(id, fn) { $(id).addEventListener('submit', event => { event.preventDefault(); action(fn); }); }
  for (const b of document.querySelectorAll('[data-page]')) b.addEventListener('click', () => navigate(b.dataset.page));
  for (const b of document.querySelectorAll('[data-role]')) b.addEventListener('click', () => action(async () => { if (settingsDirty && !await confirm('Discard unsaved settings?', 'Switching workspace keeps the saved settings and discards these unsaved edits.', 'Discard & switch')) return null; return saveSettings({...state.settings, mode: b.dataset.role, ...(state.settings.mode ? {} : {setup_done: false})}, true); }));
  $('setup-skip').addEventListener('click', () => action(() => saveSettings({...state.settings, setup_done: true}, false), 'Setup finished. You can change everything in Settings.'));
  $('settings-form').addEventListener('input', () => { settingsDirty = true; text('settings-dirty', 'Unsaved edits'); });
  $('play-copy-btn').addEventListener('click', async () => {
    const field = $('play-copy-text'), result = await copyText(field.value, navigator.clipboard);
    if (result === 'copied') { text('play-copy-note', 'Address copied.'); return; }
    field.focus(); field.select(); text('play-copy-note', 'Copying was blocked here. The address is selected: press Ctrl+C (Cmd+C on a Mac) to copy it.');
  });
  // The rooms filter sits outside the play form, so typing in it is not an edit and never reaches the handler below.
  $('rooms-filter').addEventListener('input', renderRooms);
  $('play-title-id').addEventListener('input', () => { renderPartners(); controls(); });
  // The picker's own input event fires before its change event, while the fields still hold the old text, so it must not resync here.
  $('play-form').addEventListener('input', event => { playDirty = true; if (event.target.id !== 'play-saved-select') syncPicked(); controls(); });
  $('play-saved-select').addEventListener('change', async () => {
    const select = $('play-saved-select'), e = select.value === '' ? null : pickerEntries[Number(select.value)];
    if (!e) { text('play-saved-note', ''); return; }
    // A closed drop-down changes on arrow keys, so typed text that is neither saved nor in the settings is not replaced unasked.
    const typed = $('play-server').value.trim(), typedStatus = $('play-status-url').value.trim();
    const matches = pickerEntries.some(x => x.server === typed && (x.status_url || '') === typedStatus), same = typed === (state.settings.server || '') && typedStatus === (state.settings.status_url || '');
    if ((typed || typedStatus) && !matches && !same && !await confirm('Replace your unsaved edits?', 'Choosing ' + e.name + ' replaces the Play server and status URL you are editing.', 'Use this server')) { syncPicked(); return; }
    // Only the two fields change. The Save & check server button is the one thing that contacts anything.
    $('play-server').value = e.server; $('play-status-url').value = e.status_url || ''; playDirty = true;
    text('play-saved-note', 'Filled in ' + e.name + (e.status_url ? ' with its status URL' : ', and cleared the status URL') + '. Nothing was contacted. Press Save & check server when you are ready.');
  });
  $('play-join-copy').addEventListener('click', async () => {
    const field = $('play-join-room'), result = await copyText(field.value, navigator.clipboard);
    if (result === 'copied') { text('play-join-copy-note', 'Room ID ' + field.value + ' copied.'); return; }
    field.focus(); field.select(); text('play-join-copy-note', 'Copying was blocked here. The room ID is selected: press Ctrl+C (Cmd+C on a Mac) to copy it.');
  });
  // Fill in Add server is the existing Add server step: it fills that form and the person presses Add server to save.
  $('play-join-add').addEventListener('click', () => { const fields = joinOffer && addOfferFields({server: joinOffer.server, name: ''}); if (fields) applyAddOffer(fields); });
  $('play-join-dismiss').addEventListener('click', dismissJoin);
  $('play-join-game').addEventListener('change', renderJoinPlay);
  $('play-join-play').addEventListener('click', () => action(() => {
    if (joinPlayWait(joinAt, Date.now()) > 0) return null;
    const game = joinOffer && joinPlayGames(joinOffer, savedGames().entries).find(g => g.name === $('play-join-game').value);
    if (!game || joinPlayProblem(joinOffer, joinSaved(joinOffer))) throw new Error('Play cannot start a game for this link now.');
    return playGame(game, {server: joinOffer.server, title: joinOffer.title, room: joinOffer.room}, true);
  }, null));
  $('rooms-linked-clear').addEventListener('click', () => { clearLinkedRoom(); $('rooms-filter-text').focus(); });
  $('play-saved-manage').addEventListener('click', () => { const title = $('servers-title'); title.tabIndex = -1; title.focus(); });
  $('doctor-run').addEventListener('click', () => { if (doctorRunning || !state || !state.settings.server || playDirty) return; action(runDoctor, null).then(() => $('doctor-run').focus()); });
  $('doctor-copy').addEventListener('click', async () => {
    const field = $('doctor-report'), result = await copyText(field.value, navigator.clipboard);
    if (result === 'copied') { text('doctor-copy-note', 'Report copied.'); return; }
    field.focus(); field.select(); text('doctor-copy-note', 'Copying was blocked here. The report is selected: press Ctrl+C (Cmd+C on a Mac) to copy it.');
  });
  $('lan-find').addEventListener('click', () => { if (busy || lanSearching || !authenticated || stopped || !state) return; lanConfirming = true; renderLan(); $('lan-go').focus(); });
  $('lan-cancel').addEventListener('click', () => { lanConfirming = false; renderLan(); $('lan-find').focus(); });
  $('lan-confirm').addEventListener('keydown', e => { if (e.key === 'Escape') { lanConfirming = false; renderLan(); $('lan-find').focus(); } });
  $('lan-go').addEventListener('click', () => { if (lanSearching) return; if (busy) { lanConfirming = false; renderLan(); $('lan-find').focus(); return; } action(findOnLan, null).then(() => $('lan-find').focus()); });
  $('lan-list').addEventListener('click', event => {
    const button = event.target.closest && event.target.closest('button[data-lan-use]'); if (!button) return;
    // Only the server box changes, and the old status URL is cleared with it. Nothing is saved and that server is not contacted.
    $('play-server').value = button.dataset.lanUse; $('play-status-url').value = ''; playDirty = true; syncPicked();
    lanMessage = 'Filled in ' + button.dataset.lanUse + ' and cleared the status URL. Nothing was saved, and that server was not contacted. Press Save & check server when you are ready.'; lanShown = ''; renderLan(); $('play-server').focus();
  });
  $('host-invite-refresh').addEventListener('click', () => { if (inviteBusy || !state || !inviteWanted(state, 'host')) return; text('host-invite-copy-note', ''); invite = null; inviteShown = ''; loadInvite(inviteKey || inviteWanted(state, 'host')); renderInvite(); });
  $('host-status-refresh').addEventListener('click', () => { if (hostStatusBusy || !authenticated || stopped || !state) return; const key = hosting(state.settings.mode) ? statusKey(state) : ''; if (key) loadHostStatus(key); });
  $('host-invite-list').addEventListener('click', async event => {
    const button = event.target.closest && event.target.closest('button[data-invite-copy]'); if (!button) return;
    const value = button.dataset.inviteCopy, result = await copyText(value, navigator.clipboard);
    if (result === 'copied') { text('host-invite-copy-note', value + ' copied.'); return; }
    const code = button.parentNode.querySelector('code'), selection = getSelection(), range = document.createRange();
    range.selectNodeContents(code); selection.removeAllRanges(); selection.addRange(range);
    text('host-invite-copy-note', 'Copying was blocked here. The address is selected: press Ctrl+C (Cmd+C on a Mac) to copy it.');
  });
  $('host-form').addEventListener('input', () => { hostDirty = true; });
  submit('settings-form', async () => { const result = await saveSettings(draftSettings(), true); if (result) message('Settings saved. Services start only when you choose their action.'); return result; });
  $('settings-reset').addEventListener('click', () => { settingsDirty = playDirty = hostDirty = false; fillSettings(true); });
  buildColourFields();
  $('colours-form').addEventListener('input', event => { if (event.target.id !== 'colours-text') coloursEdited(); });
  if (lightQuery) lightQuery.addEventListener('change', applyColours);
  submit('colours-form', async () => {
    const result = await api.post('/api/colours', {dark: colourDraft('dark'), light: colourDraft('light')});
    coloursDirty = false; if (result) message('Colours saved in your settings file. A box that is not #rrggbb uses its default.');
    return result;
  });
  $('colours-reset').addEventListener('click', () => {
    if (!state) return;
    for (const mode of COLOUR_MODES) for (const slot of COLOUR_SLOTS) $('colour-' + mode + '-' + slot).value = state.colours.defaults[mode][slot];
    coloursEdited(); text('colours-note', 'Default colours filled in. Press Save colours to keep them.');
  });
  $('colours-discard').addEventListener('click', () => { fillColours(true); text('colours-note', ''); });
  $('colours-export').addEventListener('click', async () => {
    if (!state) return;
    const field = $('colours-text'); field.value = exportColours(colourDraft('dark'), colourDraft('light'), state.colours.defaults);
    const result = await copyText(field.value, navigator.clipboard);
    if (result === 'copied') { text('colours-note', 'Colours copied as text. Paste them into Import on another computer.'); return; }
    field.focus(); field.select(); text('colours-note', 'Copying was blocked here. The text is selected: press Ctrl+C (Cmd+C on a Mac) to copy it.');
  });
  $('colours-import').addEventListener('click', () => {
    if (!state) return;
    let read;
    try { read = importColours($('colours-text').value, state.colours.defaults); }
    catch (error) { text('colours-note', error.message); return; }
    for (const mode of COLOUR_MODES) for (const slot of COLOUR_SLOTS) $('colour-' + mode + '-' + slot).value = read[mode][slot];
    coloursEdited();
    text('colours-note', 'Colours filled in from the text' + (read.fellBack.length ? '; the default is used for ' + read.fellBack.join(', ') : '') + '. Press Save colours to keep them.');
  });
  // One handler for the Play page's Save & check server and Home's Check, so both do the same thing.
  const playCheck = async () => { const saved = await saveSettings({...state.settings, server: $('play-server').value.trim(), status_url: $('play-status-url').value.trim()}, false); if (!saved) return null; playDirty = false; render(saved); return api.post('/api/play', {title: $('play-title-id').value.trim(), board: Number($('play-board-id').value || 0), boards: $('play-boards').checked}); };
  submit('play-form', playCheck);
  submit('host-form', async () => { const address = $('host-bind').value.trim(); const publicBind = !localBind(address); if (publicBind && !await confirm('Listen beyond this computer?', 'The game server will listen on ' + address + '. Other computers may reach this bind. No firewall or router settings will be changed.', 'Start on this address')) return null; const saved = await saveSettings({...state.settings, host_address: address, host_relay: $('host-relay').checked}); if (!saved) return null; hostDirty = false; render(saved); return api.post('/api/host/start', {confirm_public: publicBind}); });
  // Shared by the Host page's Stop owned host and Home's Stop host, with the same confirmation.
  const stopOwnedHost = async () => await confirm('Stop your hosted server?', 'Players using this owned server will be disconnected. Your remote Play target remains saved.', 'Stop owned host') ? api.post('/api/host/stop') : null;
  $('host-stop').addEventListener('click', () => action(stopOwnedHost));
  $('overview-host-stop').addEventListener('click', () => action(stopOwnedHost));
  $('overview-check').addEventListener('click', () => {
    if (busy || !authenticated || stopped || !state) return;
    if (homeCheckGate(playDirty, $('play-form').checkValidity()) === 'check') { action(playCheck); return; }
    navigate('play'); message('The Play page has unsaved or incomplete edits. Press Save & check server there.');
  });
  $('use-host').addEventListener('click', () => action(() => saveSettings({...state.settings, server: clientAddress(state.host.address)}, true), 'Play target now uses your local host. Check it explicitly from Play.'));
  submit('profile-create-form', () => api.post('/api/profile/create', {label: $('profile-name').value.trim()}));
  $('catalog-file').addEventListener('change', async () => { const seq = ++catalogSequence; rawCatalog = ''; controls(); const file = $('catalog-file').files[0]; if (!file) { text('catalog-preview', 'No catalog selected.'); return; } try { if (file.size > 4 * 1024 * 1024) throw new Error('The catalog exceeds 4 MiB.'); const raw = await file.text(); catalogBody(raw); const preview = JSON.parse(raw); if (seq !== catalogSequence) return; rawCatalog = raw; text('catalog-preview', (preview.name || 'Catalog') + ' / ' + (preview.title_id || 'missing title ID') + ' · ' + (Array.isArray(preview.trophies) ? preview.trophies.length : 0) + ' trophy definitions. Backend validation still applies.'); } catch (error) { if (seq === catalogSequence) text('catalog-preview', error.message); } finally { controls(); } });
  submit('catalog-form', async () => { const result = await api.post('/api/catalog', catalogBody(rawCatalog)); rawCatalog = ''; $('catalog-file').value = ''; text('catalog-preview', 'Catalog approved.'); return result; });
  $('trophy-title').addEventListener('change', () => renderTrophies(true));
  $('grant-start').addEventListener('click', () => action(() => api.post('/api/grant', {title: $('trophy-title').value})));
  $('grant-revoke').addEventListener('click', () => action(() => api.post('/api/revoke'), 'Game reporting revoked. The game must use its local fallback or reconnect with a new grant.'));
  $('friends-refresh').addEventListener('click', () => friendAction('list'));
  $('friend-register').addEventListener('click', () => friendAction('register'));
  $('friend-request-form').addEventListener('submit', e => { e.preventDefault(); friendAction('request', $('friend-id').value.trim()); });
  submit('export-form', async () => { try { const passphrase = $('export-passphrase').value; if (passphrase !== $('export-confirm').value) throw new Error('The passphrases do not match.'); const bytes = await api.export(passphrase), url = URL.createObjectURL(new Blob([bytes], {type: 'application/octet-stream'})), link = node('a'); link.href = url; link.download = 're-psn-profile.backup'; document.body.append(link); link.click(); link.remove(); setTimeout(() => URL.revokeObjectURL(url), 1000); message('Encrypted backup downloaded. Keep its passphrase separately.'); return null; } finally { $('export-passphrase').value = ''; $('export-confirm').value = ''; } });
  submit('restore-form', async () => { try { const file = $('restore-file').files[0]; if (!file || file.size > MAX_ARCHIVE) throw new Error('Choose a bounded encrypted profile backup.'); const archive = base64(new Uint8Array(await file.arrayBuffer())); const result = await api.post('/api/profile/restore', {archive, passphrase: $('restore-passphrase').value}); $('restore-file').value = ''; return result; } finally { $('restore-passphrase').value = ''; } });
  submit('servers-form', async () => {
    const body = serverFormBody({
      name: $('server-name').value,
      server: $('server-address').value,
      statusURL: $('server-status-url').value,
      watching: $('server-watch-rooms').checked
    }, editingServer);
    const next = await api.post('/api/servers/add', body);
    resetServerForm();
    return next;
  });
  $('server-edit-cancel').addEventListener('click', () => { resetServerForm(); $('server-name').focus(); });
  submit('games-form', async () => {
    const entries = savedServers().entries || [], chosen = $('game-server').value, e = chosen === '' ? null : entries[Number(chosen)];
    if (!e) throw new Error('Choose one of your saved servers for this game.');
    const body = gameFormBody({name: $('game-name').value, server: e.server, statusURL: e.status_url || '', player: $('game-player').value, title: $('game-title-id').value, program: $('game-program').value, args: argValues(), allowShared: $('game-allow-shared').checked}, editingGame);
    const next = await api.post('/api/games/add', body);
    const saved = ((next && next.games && next.games.entries) || []).find(g => g.name === body.name);
    resetGameForm();
    message(saved && saved.program ? 'Saved ' + saved.name + '. Play starts ' + saved.program + '.' : 'Saved ' + body.name + '.');
    return next;
  });
  $('game-edit-cancel').addEventListener('click', () => { resetGameForm(); $('game-name').focus(); });
  $('game-args-add').addEventListener('click', () => {
    if (argValues().length >= MAX_GAME_ARGS) { message('A game\'s program takes at most ' + MAX_GAME_ARGS + ' arguments.', true); return; }
    const box = argBox(''); $('game-args').append(box); show('game-args-none', false); box.focus();
  });
  $('games-line-copy').addEventListener('click', async () => {
    const field = $('games-line'), result = await copyText(field.value, navigator.clipboard);
    if (result === 'copied') { text('games-line-note', 'Line copied.'); return; }
    field.focus(); field.select(); text('games-line-note', 'Copying was blocked here. The line is selected: press Ctrl+C (Cmd+C on a Mac) to copy it.');
  });
  $('servers-check-all').addEventListener('click', () => action(checkAllServers, null));
  // Clear history asks on the page first (a step under the button, as the network search does), then clears every server.
  const closeHistoryConfirm = () => { historyConfirming = false; renderHistoryConfirm(); $('servers-history-clear').focus(); };
  $('servers-history-clear').addEventListener('click', () => {
    if (busy || !authenticated || stopped || !state) return;
    const words = historyClearWords(savedServers().entries);
    if (!words.count) { historyConfirming = false; renderHistoryConfirm(); message(words.text); return; }
    text('servers-history-confirm-text', words.text); historyConfirming = true; renderHistoryConfirm(); $('servers-history-go').focus();
  });
  $('servers-history-cancel').addEventListener('click', closeHistoryConfirm);
  $('servers-history-confirm').addEventListener('keydown', e => { if (e.key === 'Escape') closeHistoryConfirm(); });
  $('servers-history-go').addEventListener('click', () => { historyConfirming = false; renderHistoryConfirm(); action(clearAllHistory, null).then(() => $('servers-history-clear').focus()); });
  $('servers-export').addEventListener('click', () => action(exportServers, null));
  $('servers-import-file').addEventListener('change', () => action(importServers, null));
  $('refresh-state').addEventListener('click', () => readState());
  $('shutdown').addEventListener('click', () => action(async () => { if (!await confirm('Stop the local app?', state.host.running ? 'This also stops the server owned by this app and revokes game reporting. Close this tab instead to leave them running.' : 'This revokes any local game grant. Ordinary game networking and separately hosted servers are unaffected.', 'Stop app')) return null; await api.post('/api/shutdown'); stopped = true; authenticated = false; try { sessionStorage.removeItem(SESSION_KEY); } catch {} message('The app has stopped. You can close this tab.'); text('bridge-state', 'App stopped'); return null; }));
  controls();
  (async () => {
    let offer = null, join = null;
    try { const capture = takeToken(location, history, () => sessionStorage); const token = await openSession(capture, () => sessionStorage, fetch.bind(window), fields => { offer = fields; }, fields => { join = fields; }); const windowKey = windowKeyOf(window); api = makeAPI(token, fetch.bind(window), windowKey); authenticated = true; controls(); await readState(true); const note = windowOnlyNote(state, windowKey); if (note) message(note); if (offer) applyAddOffer(offer); else if (join) applyJoinOffer(join); }
    catch (error) { fail(error); text('bridge-state', 'Private session unavailable'); controls(); }
  })();
  const poll = setInterval(() => { if (!document.hidden) readState(); }, 4000);
  addEventListener('pagehide', () => { clearInterval(poll); });
})();
