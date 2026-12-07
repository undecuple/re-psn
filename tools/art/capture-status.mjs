// Takes one screenshot of the server's status page in headless Chromium; used by capture-status.sh only.
//   node tools/art/capture-status.mjs DEBUG_PORT URL OUT.png
// pin.mjs freezes the page clock and replaces the measured values in /api/stats (round trips, room ages, uptime) with
// fixed example values, so two runs give the same bytes; status-frame.js frames the page as the README shows it.
import {createRequire} from 'node:module';
import {connect} from '../site_browser_cdp.mjs';
import {pinPage} from './pin.mjs';

const [port, url, out] = process.argv.slice(2);
const {prepareStatusScreenshot} = createRequire(import.meta.url)('./status-frame.js');
const c = await connect(Number(port));
await pinPage(c, 1000, 420);
await c.call('Page.navigate', {url});
await c.waitFor(`document.readyState === 'complete' && !!document.querySelector('#toolbar') && !document.querySelector('#toolbar').hidden`);
// The first values on the page come from the server's own HTML; one refresh replaces them with the pinned /api/stats answer.
await c.evaluate(`document.querySelector('#refresh').click()`);
await c.waitFor(`/^Updated /.test(document.querySelector('#refresh-state').textContent)`);
// The shot is of alice's room and score; fail rather than take a picture of an empty server.
await c.waitFor(`document.querySelector('#rooms-body').textContent.includes('alice') && document.querySelector('#boards-body').textContent.includes('alice')`);
await prepareStatusScreenshot({
  evaluate: expression => c.evaluate(expression),
  viewport: (width, height) => c.call('Emulation.setDeviceMetricsOverride', {width, height, deviceScaleFactor: 1, mobile: false}),
});
await new Promise(r => setTimeout(r, 400));
await c.screenshot(out);
process.exit(0);
