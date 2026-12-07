// Makes a page screenshot repeatable; used by capture-app.mjs and capture-status.mjs only.
// pinPage(c) pins the window's time zone, language and colour scheme, freezes the page clock at FIXED_NOW, and passes the
// page's own same-origin /api/ JSON answers through fixed() before the page reads them: every time stamp (a field ending
// in _at, except expires_at) becomes two minutes before FIXED_NOW, every measured round trip 18 ms, every room age two
// minutes, uptime 1h30m0s, and any public account ID (rp1-...) one example ID. The answer is re-encoded with JSON.parse,
// so an integer above 2^53 would lose precision; the synthetic data used here has none.
export const FIXED_NOW = Date.UTC(2026, 11, 1, 12, 0, 0);

const source = `(() => {
  const NOW = ${FIXED_NOW}, RealDate = Date;
  function FixedDate(...a) { return new.target ? (a.length ? new RealDate(...a) : new RealDate(NOW)) : new RealDate(NOW).toString(); }
  FixedDate.prototype = RealDate.prototype; FixedDate.now = () => NOW; FixedDate.UTC = RealDate.UTC; FixedDate.parse = RealDate.parse;
  globalThis.Date = FixedDate;
  const MS = new Set(['round_trip_ms', 'rtt_ms', 'best_ms', 'worst_ms']);
  const fixed = (v, k) => {
    if (Array.isArray(v) && k === 'last') return v.map(r => Array.isArray(r) && r.length === 2 ? [r[0], 18] : fixed(r));
    if (Array.isArray(v) && k === 'rtt_ms') return v.map(x => typeof x === 'number' ? 18 : x);
    if (Array.isArray(v)) return v.map(x => fixed(x));
    if (v && typeof v === 'object') { const o = {}; for (const [key, x] of Object.entries(v)) o[key] = fixed(x, key); return o; }
    if (typeof v === 'number' && k && k.endsWith('_at') && k !== 'expires_at' && v > 0) return v > 1e12 ? NOW - 120000 : Math.floor(NOW / 1000) - 120;
    if (typeof v === 'number' && MS.has(k) && v >= 0) return 18;
    if (k === 'age' && typeof v === 'string' && v) return '2m0s';
    if (k === 'uptime_seconds' && typeof v === 'number') return 5400;
    if (k === 'uptime' && typeof v === 'string') return '1h30m0s';
    if (typeof v === 'string') return v.replace(/rp1-[0-9a-f]{64}/g, 'rp1-' + '5ca1ab1e'.repeat(8));
    return v;
  };
  const realFetch = globalThis.fetch;
  globalThis.fetch = async (input, init) => {
    const response = await realFetch(input, init);
    const url = new URL(input instanceof Request ? input.url : String(input), location.href);
    if (url.origin !== location.origin || !url.pathname.startsWith('/api/') || !(response.headers.get('content-type') || '').includes('json')) return response;
    const body = JSON.stringify(fixed(await response.json()));
    return new Response(body, {status: response.status, statusText: response.statusText, headers: response.headers});
  };
})();`;

export async function pinPage(c, width, height) {
  await c.call('Emulation.setDeviceMetricsOverride', {width, height, deviceScaleFactor: 1, mobile: false});
  await c.call('Emulation.setTimezoneOverride', {timezoneId: 'UTC'});
  await c.call('Emulation.setLocaleOverride', {locale: 'en-US'});
  await c.call('Emulation.setEmulatedMedia', {features: [{name: 'prefers-color-scheme', value: 'dark'}, {name: 'prefers-reduced-motion', value: 'reduce'}]});
  await c.call('Page.addScriptToEvaluateOnNewDocument', {source});
}
