const {test} = require('node:test');
const assert = require('node:assert/strict');
const {contrast, colourError, settings, parseStats, displayName, memberParts, leaderText} = require('../server/status.js');
const colours = {page:'#000000', surface:'#111111', text:'#ffffff', muted:'#dddddd', accent:'#eeeeee', good:'#eeeeee', warn:'#eeeeee', bad:'#eeeeee'};
test('status polling preserves signed scores and unsigned identifiers beyond the safe integer range', () => {
  for (const number of ['9007199254740993', '9223372036854775807', '-9223372036854775808', '18446744073709551615']) {
    assert.equal(parseStats('{"best":'+number+'}').best, number);
  }
  assert.equal(parseStats('{"best":100}').best, 100);
  const text = 'alice "score":9223372036854775807 \\ room';
  assert.equal(parseStats(JSON.stringify({title:text})).title, text);
  assert.throws(() => parseStats('{"best":01}'), SyntaxError);
});
test('contrast follows WCAG luminance and is symmetric', () => {
  assert.equal(contrast('#000000', '#ffffff'), 21);
  assert.equal(contrast('#282828', '#d4be98'), contrast('#d4be98', '#282828'));
});
test('custom themes require all slots, six hex digits and contrast on both backgrounds', () => {
  assert.equal(colourError(colours), '');
  assert.match(colourError({...colours, accent:'url(https://invalid/)'}), /rrggbb/);
  assert.match(colourError({...colours, bad:'#111111'}), /4.5:1/);
  assert.match(colourError({...colours, surface:'#ffffff'}), /surface/);
  assert.match(colourError({...colours, muted:undefined}), /rrggbb/);
});
test('stored settings are bounded and unrelated fields never propagate', () => {
  assert.deepEqual(settings(null), settings('invalid'));
  assert.deepEqual(settings({theme:'unknown', size:'999', density:'broken', token:'secret'}), settings(null));
  const value = settings({theme:'light', size:'18', density:'compact', colours:{light:{...colours, extra:'secret'}, dark:{...colours, text:'#000000'}}});
  assert.equal(value.theme, 'light');
  assert.equal(value.size, '18');
  assert.equal(value.density, 'compact');
  assert.deepEqual(value.colours, {light:colours});
});
// The shared hostile names (server/testdata/hostile_names.json), decoded as JSON delivers them: each invalid UTF-8 byte becomes
// U+FFFD, which the rule shows as one '?', as the byte itself would be.
const nameAttacks = JSON.parse(require('node:fs').readFileSync(require('node:path').join(__dirname, '../server/testdata/hostile_names.json'), 'utf8'))
  .names.map(n => [new TextDecoder().decode(Buffer.from(n.name_hex, 'hex')), n.shown]);
test('members show a display tag or the signed-in mark as separate parts, and nothing from a server before tags', () => {
  const room = {members: ['Ratchet', 'Clank', 'Qwark', 'Nefarious'], tags: ['a3f9', 'ffff', 'A3F9', '<b>'], signed_in: [false, true, false, false], rtt_ms: [23]};
  assert.deepEqual(memberParts(room), [
    {name: 'Ratchet', mark: '', tag: 'a3f9', rtt: ' (23 ms)'}, {name: 'Clank', mark: '✓', tag: '', rtt: ''},
    {name: 'Qwark', mark: '', tag: '', rtt: ''}, {name: 'Nefarious', mark: '', tag: '', rtt: ''}]);
  assert.deepEqual(memberParts({members: ['Old']}), [{name: 'Old', mark: '', tag: '', rtt: ''}]);
  assert.deepEqual(memberParts({}), []);
});
test('the status page shows every hostile name by the allow list, so none forges a mark, a tag or a neighbour', () => {
  for (const [name, shown] of nameAttacks) assert.equal(displayName(name), shown, name);
  const room = {members: nameAttacks.map(([name]) => name), tags: nameAttacks.map((_, i) => (0xa000 + i).toString(16)), signed_in: nameAttacks.map(() => false)};
  const parts = memberParts(room);
  assert.deepEqual(parts.map(p => p.name), nameAttacks.map(([, shown]) => shown));
  assert.ok(parts.every(p => /^[A-Za-z0-9_?-]*$/.test(p.name) && p.mark === ''));
});
test('leaderboard leaders are shown by the same rule', () => {
  for (const [name, shown] of nameAttacks) assert.equal(leaderText({entries: 1, leader: name, best: 7}), shown + ' (7)', name);
  assert.equal(leaderText({entries: 0, leader: 'x'}), 'No scores yet');
});
