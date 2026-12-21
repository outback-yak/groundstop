#!/usr/bin/env node
// pagecheck: open a web page in headless Chromium, replay a short timeline (waits, key presses,
// clicks, page scripts, screenshots) and print a SHORT report: errors with file:line, WebGL renderer,
// each screenshot's brightness/contrast/colour and frames per second, overflow and broken images.
//
//   node /usr/local/lib/groundstop/pagecheck.mjs [page] [options]
//     page                 an HTML file under the served folder (default index.html), or a URL such as
//                          http://localhost:5173/ for a dev server you started yourself
//     --root DIR           folder to serve a file page from (default: the current folder)
//     --shot NAME@S        screenshot .shots/NAME.png S seconds after load (repeatable; default page@3)
//     --key "KEY:MS@S"     hold KEY (w, ArrowUp, Space, Shift, Enter...) for MS ms from S seconds
//     --click "SELECTOR@S" click the first element matching a CSS selector at S seconds
//     --run "JS@S"         run JS in the page at S seconds (repeatable), e.g. --run "game.start()@2"
//     --eval "JS"          evaluate JS at the end and print its result as JSON
//     --size WxH           viewport (default 1280x720; use 390x844 for a phone)
//     --full               full-page screenshots instead of the first screen
//     --out DIR            screenshot folder (default .shots under the served folder or the current one)
//
// Pages are served over http with caching off, so every run sees your latest files. In the sandbox
// WebGL is drawn in software (no GPU): 1-10 fps is normal here and says nothing about a real GPU.
// Exit code 1 means it found errors. Look at the PNGs yourself if you can read images.
import http from 'node:http';
import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';

const HELP = fs.readFileSync(new URL(import.meta.url)).toString().split('\n').slice(1, 21).map(l => l.replace(/^\/\/ ?/, '')).join('\n');
const args = process.argv.slice(2);
const opt = { page: null, root: process.cwd(), shots: [], keys: [], clicks: [], runs: [], eval: null, size: [1280, 720], full: false, out: null };
const fail = (msg) => { console.error(`pagecheck: ${msg} (see --help)`); process.exit(2); };
for (let i = 0; i < args.length; i++) {
  const a = args[i], v = () => (i + 1 < args.length ? args[++i] : fail(`${a} needs a value`));
  const at = (s) => { const k = s.lastIndexOf('@'); const t = +s.slice(k + 1); if (k < 0 || !Number.isFinite(t)) fail(`"${s}" needs @seconds at the end`); return [s.slice(0, k), t]; };
  if (a === '--root') opt.root = path.resolve(v());
  else if (a === '--shot') { const [n, t] = at(v()); opt.shots.push({ t, name: n.replace(/[^\w.-]/g, '_') || 'shot' }); }
  else if (a === '--key') { const [spec, t] = at(v()); const k = spec.lastIndexOf(':'); opt.keys.push({ t, key: k < 1 ? spec : spec.slice(0, k), ms: k < 1 ? 500 : +spec.slice(k + 1) }); }
  else if (a === '--click') { const [sel, t] = at(v()); opt.clicks.push({ t, sel }); }
  else if (a === '--run') { const [js, t] = at(v()); opt.runs.push({ t, js }); }
  else if (a === '--eval') opt.eval = v();
  else if (a === '--size') { opt.size = v().split('x').map(Number); if (opt.size.length !== 2 || !opt.size.every(n => n > 0)) fail('--size takes WxH, e.g. 1280x720'); }
  else if (a === '--full') opt.full = true;
  else if (a === '--out') opt.out = path.resolve(v());
  else if (a === '-h' || a === '--help') { console.log(HELP); process.exit(0); }
  else if (!a.startsWith('--') && opt.page === null) opt.page = a;
  else fail(`unknown option ${a}`);
}
if (!opt.shots.length) opt.shots.push({ t: 3, name: 'page' });

// playwright-core is installed globally in the sandbox; Node finds it from this file's folder. On the
// host the driver names a copy it found (GROUNDSTOP_PLAYWRIGHT), and says where one would go.
let chromium;
const playwrightAt = [process.env.GROUNDSTOP_PLAYWRIGHT, '/usr/local/lib/node_modules/playwright-core'].filter(Boolean);
try { ({ chromium } = await import('playwright-core')); }
catch {
  for (const dir of playwrightAt) {
    try { ({ chromium } = await import(path.join(dir, 'index.mjs'))); break; } catch {}
  }
  if (!chromium) {
    if (process.platform === 'darwin') {
      const prefix = process.env.GROUNDSTOP_PLAYWRIGHT_PREFIX;
      fail('playwright-core is not installed on this Mac. With the user\'s OK, install it once with:\n  ' +
        (prefix ? `npm install --prefix ${JSON.stringify(prefix)} playwright-core` : 'npm install -g playwright-core') +
        '\nIt drives the Mac\'s Google Chrome and downloads no browser.');
    }
    fail('playwright-core is not installed here; this image has no headless browser');
  }
}

// What to open: a URL as it is, or a file served from the root folder.
let url, server = null, base = opt.root;
const target = opt.page ?? 'index.html';
if (/^https?:\/\//i.test(target)) url = target;
else {
  const [file, query = ''] = target.split(/\?(.*)/s);
  let abs = path.resolve(opt.root, file);
  if (fs.existsSync(abs) && fs.statSync(abs).isDirectory()) abs = path.join(abs, 'index.html');
  if (!fs.existsSync(abs)) fail(`${abs} does not exist`);
  if (path.relative(opt.root, abs).startsWith('..')) base = path.dirname(abs); // outside the root: serve its own folder
  const rel = path.relative(base, abs).split(path.sep).map(encodeURIComponent).join('/');
  const types = { '.html': 'text/html', '.js': 'text/javascript', '.mjs': 'text/javascript', '.css': 'text/css', '.json': 'application/json',
    '.png': 'image/png', '.jpg': 'image/jpeg', '.jpeg': 'image/jpeg', '.gif': 'image/gif', '.webp': 'image/webp', '.svg': 'image/svg+xml',
    '.wasm': 'application/wasm', '.glb': 'model/gltf-binary', '.gltf': 'model/gltf+json', '.mp3': 'audio/mpeg', '.ogg': 'audio/ogg', '.wav': 'audio/wav', '.woff2': 'font/woff2' };
  server = http.createServer((req, res) => {
    let p = path.join(base, decodeURIComponent(req.url.split('?')[0]));
    if (p.endsWith(path.sep)) p = path.join(p, 'index.html');
    if (!p.startsWith(base) || !fs.existsSync(p) || fs.statSync(p).isDirectory()) { res.writeHead(404); return res.end('not found'); }
    res.writeHead(200, { 'content-type': types[path.extname(p).toLowerCase()] || 'application/octet-stream', 'cache-control': 'no-store' });
    fs.createReadStream(p).pipe(res);
  });
  await new Promise(r => server.listen(0, '127.0.0.1', r));
  url = `http://127.0.0.1:${server.address().port}/${rel}${query ? '?' + query : ''}`;
}
const shotsDir = opt.out ?? path.join(server ? base : process.cwd(), '.shots');
fs.mkdirSync(shotsDir, { recursive: true });

// Minimal PNG decoder (8-bit RGB/RGBA, non-interlaced) -> sampled stats.
function pngStats(buf) {
  let pos = 8, w, h, ct; const idat = [];
  while (pos < buf.length) {
    const len = buf.readUInt32BE(pos), type = buf.toString('ascii', pos + 4, pos + 8), data = buf.subarray(pos + 8, pos + 8 + len);
    if (type === 'IHDR') { w = data.readUInt32BE(0); h = data.readUInt32BE(4); ct = data[9]; }
    if (type === 'IDAT') idat.push(data);
    pos += 12 + len;
  }
  const bpp = ct === 6 ? 4 : 3, stride = w * bpp, raw = zlib.inflateSync(Buffer.concat(idat));
  const px = Buffer.alloc(h * stride);
  for (let y = 0; y < h; y++) {
    const f = raw[y * (stride + 1)], line = raw.subarray(y * (stride + 1) + 1, (y + 1) * (stride + 1));
    for (let x = 0; x < stride; x++) {
      const a = x >= bpp ? px[y * stride + x - bpp] : 0, b = y ? px[(y - 1) * stride + x] : 0, c = x >= bpp && y ? px[(y - 1) * stride + x - bpp] : 0;
      let v = line[x];
      if (f === 1) v += a; else if (f === 2) v += b; else if (f === 3) v += (a + b) >> 1;
      else if (f === 4) { const p = a + b - c, pa = Math.abs(p - a), pb = Math.abs(p - b), pc = Math.abs(p - c); v += pa <= pb && pa <= pc ? a : pb <= pc ? b : c; }
      px[y * stride + x] = v & 255;
    }
  }
  const colors = new Set(); let lum = 0, lum2 = 0, chroma = 0, n = 0;
  for (let y = 5; y < h; y += Math.max(1, Math.floor(h / 60))) for (let x = 5; x < w; x += Math.max(1, Math.floor(w / 60))) {
    const i = y * stride + x * bpp, r = px[i], g = px[i + 1], bl = px[i + 2];
    const L = 0.299 * r + 0.587 * g + 0.114 * bl;
    colors.add(`${r >> 4},${g >> 4},${bl >> 4}`); lum += L; lum2 += L * L; chroma += Math.max(r, g, bl) - Math.min(r, g, bl); n++;
  }
  const mean = lum / n;
  return { distinctColors: colors.size, meanBrightness: Math.round(mean), contrast: Math.round(Math.sqrt(Math.max(0, lum2 / n - mean * mean))), colourfulness: Math.round(chroma / n) };
}

const errors = [];
const linux = process.platform === 'linux';
const launchOptions = linux
  ? { executablePath: '/usr/bin/chromium', headless: true, args: ['--no-sandbox', '--disable-dev-shm-usage', '--use-angle=gl-egl', '--ignore-gpu-blocklist',
      '--autoplay-policy=no-user-gesture-required',
      // no calls home: Chromium's component updater and time checks otherwise try Google at start
      '--disable-component-update', '--disable-background-networking', '--disable-features=NetworkTimeServiceQuerying',
      '--no-first-run', '--no-default-browser-check'] }
  : { channel: 'chrome', headless: true, args: ['--use-angle=metal', '--enable-gpu', '--ignore-gpu-blocklist'] };
let browser;
try { browser = await chromium.launch(launchOptions); }
catch (err) {
  if (!linux && /chrome|executable|channel/i.test(String(err?.message ?? err)))
    fail('Google Chrome was not found on this Mac. The checker drives the installed Chrome (it downloads no browser): ask the user to install Chrome, or check the page another way.');
  throw err;
}
const page = await browser.newPage({ viewport: { width: opt.size[0], height: opt.size[1] } });
page.setDefaultTimeout(linux ? 90000 : 30000);
// count the frames the page asks for, so the report can say how fast it drew here
await page.addInitScript(() => {
  window.__frames = 0; const raf = window.requestAnimationFrame.bind(window);
  window.requestAnimationFrame = (cb) => raf((t) => { window.__frames++; cb(t); });
});
page.on('pageerror', e => {
  const frame = (e.stack || '').split('\n').map(l => l.match(/\/([^/\s)]+\.(?:js|mjs|html)):(\d+):(\d+)/)).find(Boolean);
  errors.push(`pageerror: ${e.message}${frame ? `  (at ${frame[1]}:${frame[2]}:${frame[3]})` : ''}`);
});
page.on('console', m => {
  if (/Failed to load resource/.test(m.text())) return; // the response handler names the URL
  if (m.type() === 'error' || m.type() === 'warning') {
    const loc = m.location?.(); const where = loc?.url ? `  (at ${loc.url.split('/').pop()}:${loc.lineNumber + 1})` : '';
    errors.push(`console.${m.type()}: ${m.text()}${where}`);
  }
});
page.on('requestfailed', r => errors.push(`request failed: ${r.url()} (${r.failure()?.errorText})`));
page.on('response', r => { if (r.status() >= 400 && !r.url().endsWith('/favicon.ico')) errors.push(`HTTP ${r.status()}: ${r.url()}`); });

// one timeline, in time order; a screenshot goes after anything else at the same moment
const events = [
  ...opt.keys.flatMap(k => [{ t: k.t, kind: 'down', key: k.key }, { t: k.t + k.ms / 1000, kind: 'up', key: k.key }]),
  ...opt.clicks.map(c => ({ t: c.t, kind: 'click', sel: c.sel })),
  ...opt.runs.map(r => ({ t: r.t, kind: 'run', js: r.js })),
  ...opt.shots.map(s => ({ t: s.t, kind: 'shot', name: s.name })),
].sort((a, b) => a.t - b.t || (a.kind === 'shot') - (b.kind === 'shot'));

const out = [`page: ${url}`];
const shotLines = [];
let t0 = Date.now();
const now = () => (Date.now() - t0) / 1000;
try {
  const gotoStart = Date.now();
  await page.goto(url, { waitUntil: 'load', timeout: 60000 });
  out.push(`loaded in ${((Date.now() - gotoStart) / 1000).toFixed(1)} s; title: ${JSON.stringify((await page.title()).slice(0, 80))}`);
  t0 = Date.now();
  let lastFrames = 0, lastT = 0;
  for (const e of events) {
    const wait = e.t - now();
    if (wait > 0) await page.waitForTimeout(wait * 1000);
    if (e.kind === 'down') await page.keyboard.down(e.key).catch(err => errors.push(`--key ${e.key}: ${err.message.split('\n')[0]}`));
    else if (e.kind === 'up') await page.keyboard.up(e.key).catch(() => {});
    else if (e.kind === 'click') await page.click(e.sel, { timeout: 5000 }).catch(err => errors.push(`--click "${e.sel}" failed: ${err.message.split('\n')[0]}`));
    else if (e.kind === 'run') {
      try { await page.evaluate(e.js); } catch (err) { errors.push(`--run "${e.js.slice(0, 60)}" failed: ${err.message.split('\n')[0]}`); }
    } else if (e.kind === 'shot') {
      const file = path.join(shotsDir, e.name + '.png');
      const buf = await page.screenshot({ path: file, fullPage: opt.full, timeout: linux ? 120000 : 30000 });
      const frames = await page.evaluate(() => window.__frames).catch(() => 0);
      const tNow = now(), fps = (frames - lastFrames) / Math.max(0.001, tNow - lastT);
      lastFrames = frames; lastT = tNow;
      const st = pngStats(buf), flags = [];
      if (st.distinctColors < 3) flags.push('LOOKS BLANK: one flat colour');
      else if (st.meanBrightness < 20 && st.contrast < 15) flags.push('VERY DARK: almost nothing is visible');
      else if (st.distinctColors < 6) flags.push('mostly one colour: fine for a plain page, but a scene drew little');
      else if (st.contrast < 15) flags.push('LOW CONTRAST');
      const shown = path.relative(process.cwd(), file);
      shotLines.push(`  ${shown.startsWith('..') ? file : shown}  at ${tNow.toFixed(1)} s  ${st.meanBrightness} / ${st.contrast} / ${st.colourfulness}  ${frames ? fps.toFixed(1) + ' fps here' : 'no animation frames'}${flags.length ? '  <-- ' + flags.join('; ') : ''}`);
    }
  }
  out.push('screenshots (brightness 0-255 / contrast / colourfulness, frames per second since the previous one):');
  out.push(...shotLines);
  const facts = await page.evaluate(() => {
    const canvases = [...document.querySelectorAll('canvas')];
    let gl = null;
    if (canvases.length) {
      const c = document.createElement('canvas').getContext('webgl2');
      const ext = c && c.getExtension('WEBGL_debug_renderer_info');
      gl = !c ? 'none' : ext ? c.getParameter(ext.UNMASKED_RENDERER_WEBGL) : c.getParameter(c.RENDERER);
    }
    const W = document.documentElement.clientWidth;
    const wide = document.documentElement.scrollWidth > W + 1
      ? [...document.querySelectorAll('body *')].filter(el => el.getBoundingClientRect().right > W + 1).slice(0, 4)
          .map(el => el.tagName.toLowerCase() + (el.id ? '#' + el.id : '') + (el.classList[0] ? '.' + el.classList[0] : ''))
      : [];
    const broken = [...document.images].filter(i => i.complete && i.naturalWidth === 0).slice(0, 4).map(i => i.getAttribute('src'));
    return { canvases: canvases.length, gl, wide, broken };
  }).catch(() => null);
  if (facts?.canvases) out.push(`canvases: ${facts.canvases}; webgl2: ${facts.gl}${facts.gl === 'none' ? '  <-- NO WEBGL: the browser setup is broken, not your code' : linux ? '  (software rendering: low fps here is expected)' : ''}`);
  if (facts?.wide.length) errors.push(`horizontal overflow: the page is wider than the window; these stick out: ${facts.wide.join(', ')}`);
  if (facts?.broken.length) errors.push(`broken images: ${facts.broken.join(', ')}`);
  if (opt.eval) {
    try { out.push(`eval: ${JSON.stringify(await page.evaluate(opt.eval)).slice(0, 1500)}`); }
    catch (err) { errors.push(`--eval failed: ${err.message.split('\n')[0]}`); }
  }
} catch (e) {
  if (shotLines.length) { out.push('screenshots so far:'); out.push(...shotLines); }
  errors.push(`check aborted at ${now().toFixed(1)} s: ${e.message.split('\n')[0]}`);
}
await browser.close().catch(() => {});
server?.close();

const uniq = [...new Set(errors)];
out.push(uniq.length ? `ERRORS (${uniq.length} unique):` : 'ERRORS: none');
for (const e of uniq.slice(0, 12)) out.push('  ' + e.slice(0, 300));
if (uniq.length > 12) out.push(`  ...and ${uniq.length - 12} more`);
console.log(out.join('\n'));
process.exit(uniq.length ? 1 : 0);
