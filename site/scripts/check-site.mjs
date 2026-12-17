// Checks the built site in dist/, and fails the build when something is wrong:
//
//   - every link between pages leads to a page that exists, and its #anchor to an element there;
//   - every script, style sheet, image and font comes from the site itself;
//   - the search index is there and holds every page.
//
// Then it prints the pages and the size of the build. It reads the files Astro wrote, so it
// checks what a reader gets, Starlight's own links included.
//
//     node scripts/check-site.mjs          after `astro build`; `npm run build` runs both

import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const dist = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '../dist');
if (!fs.existsSync(dist)) {
	console.error('check-site: there is no dist/ folder; run "npm run build" first');
	process.exit(1);
}
const base = (process.env.SITE_BASE || '').replace(/\/$/, '');

const walk = (dir) =>
	fs.readdirSync(dir, { withFileTypes: true }).flatMap((e) => (e.isDirectory() ? walk(path.join(dir, e.name)) : [path.join(dir, e.name)]));
const files = walk(dist);
const pages = files.filter((f) => f.endsWith('.html'));
const decode = (s) => s.replace(/&amp;/g, '&').replace(/&#x27;|&#39;/g, "'").replace(/&quot;/g, '"').replace(/&lt;/g, '<').replace(/&gt;/g, '>');
const urlOf = (file) => base + '/' + path.relative(dist, file).split(path.sep).join('/').replace(/index\.html$/, '');

// Each page's anchors: every id, and names for old-style anchors.
const anchors = new Map();
const html = new Map();
for (const page of pages) {
	const text = fs.readFileSync(page, 'utf8');
	html.set(page, text);
	anchors.set(page, new Set([...text.matchAll(/\s(?:id|name)="([^"]*)"/g)].map((m) => decode(m[1]))));
}

/** The file in dist/ a URL path of this site is served from, if there is one. */
function fileFor(pathname) {
	if (base && !pathname.startsWith(base + '/') && pathname !== base) return null;
	const rel = decodeURIComponent(pathname.slice(base.length)).replace(/^\//, '');
	const direct = path.join(dist, rel);
	if (fs.existsSync(direct) && fs.statSync(direct).isFile()) return direct;
	const index = path.join(dist, rel, 'index.html');
	return fs.existsSync(index) ? index : null;
}

const problems = [];
const external = new Set();
let links = 0;
for (const page of pages) {
	const text = html.get(page);
	const here = new URL(urlOf(page), 'http://site.invalid');
	const where = urlOf(page);
	// What the browser fetches by itself must be the site's own.
	for (const m of text.matchAll(/<(script|img|source|iframe|video|audio|link)\b[^>]*?\s(?:src|href|srcset)="([^"]+)"[^>]*>/g)) {
		const [tag, kind, value] = [m[0], m[1], decode(m[2])];
		if (kind === 'link' && !/rel="(?:stylesheet|preload|modulepreload|icon|shortcut icon|manifest|prefetch)"/.test(tag)) continue;
		const target = new URL(value.split(/[\s,]/)[0], here);
		if (target.host !== here.host) problems.push(`${where}: loads ${value} from another host`);
		else if (!fileFor(target.pathname)) problems.push(`${where}: loads ${value}, which is not in the build`);
	}
	for (const m of text.matchAll(/<a\b[^>]*?\shref="([^"]*)"/g)) {
		const href = decode(m[1]);
		if (/^(mailto:|tel:|javascript:)/i.test(href)) continue;
		const target = new URL(href, here);
		if (target.host !== here.host) {
			external.add(target.href);
			continue;
		}
		links++;
		const file = fileFor(target.pathname);
		if (!file) {
			problems.push(`${where}: links to ${href}, and there is no such page`);
			continue;
		}
		const id = decodeURIComponent(target.hash.slice(1));
		if (id && file.endsWith('.html') && !anchors.get(file).has(id)) {
			problems.push(`${where}: links to ${href}, and that page has no "${id}"`);
		}
	}
}

// Style sheets may not fetch from elsewhere either (fonts, images, imports).
for (const file of files.filter((f) => f.endsWith('.css'))) {
	for (const m of fs.readFileSync(file, 'utf8').matchAll(/(?:url\(\s*['"]?|@import\s+['"])((?:https?:)?\/\/[^'")\s]+)/g)) {
		problems.push(`${path.relative(dist, file)}: fetches ${m[1]} from another host`);
	}
}

// Search: Pagefind's files, and one indexed page for every page with content.
const entry = path.join(dist, 'pagefind/pagefind-entry.json');
let indexed = 0;
if (!fs.existsSync(entry) || !fs.existsSync(path.join(dist, 'pagefind/pagefind.js'))) {
	problems.push('the search index (dist/pagefind) is missing');
} else {
	indexed = Object.values(JSON.parse(fs.readFileSync(entry, 'utf8')).languages).reduce((n, l) => n + l.page_count, 0);
	const expected = pages.filter((p) => html.get(p).includes('data-pagefind-body')).length;
	if (indexed !== expected) problems.push(`the search index holds ${indexed} pages, and ${expected} pages have content to search`);
}

const size = (n) => (n >= 1024 * 1024 ? (n / 1024 / 1024).toFixed(1) + ' MB' : Math.round(n / 1024) + ' kB');
const bytes = (list) => list.reduce((n, f) => n + fs.statSync(f).size, 0);
const group = (test) => files.filter(test);
console.log(`\nPages (${pages.length}):`);
for (const page of pages.map(urlOf).sort()) console.log('  ' + page);
const diagram = group((f) => /[\\/]_astro[\\/]/.test(f) && f.endsWith('.js'));
const search = group((f) => f.includes(`${path.sep}pagefind${path.sep}`));
console.log(`\nBuild: ${size(bytes(files))} in ${files.length} files`);
console.log(`  pages (HTML)          ${size(bytes(pages))}`);
console.log(`  search index          ${size(bytes(search))} in ${search.length} files`);
console.log(`  scripts               ${size(bytes(diagram))} in ${diagram.length} files (nearly all of it the diagram library, fetched only by a page with a diagram)`);
console.log(`  everything else       ${size(bytes(files) - bytes(pages) - bytes(search) - bytes(diagram))}`);
console.log(`\nLinks: ${links} between pages checked, ${external.size} to other sites (not checked); search index: ${indexed} pages`);

if (problems.length > 0) {
	console.error(`\n${problems.length} problem${problems.length === 1 ? '' : 's'}:`);
	for (const p of problems) console.error('  ' + p);
	process.exit(1);
}
console.log('No problems found.');
