// Writes the generated pages of the site from the repository's own files.
//
// The repository's Markdown (README.md, docs/*.md) and two help texts in the Go code are the
// only copy of what they say. This script reads them and writes one page per entry of
// sources.mjs into src/content/docs as `<slug>.gen.md`, which git ignores. It changes three
// things on the way, and nothing else:
//
//   - the first heading becomes the page's title;
//   - a link to another file of the repository becomes a link to that file's page, or to the
//     file in the repository when it has no page; "SPEC section 7" and "section 7" become links
//     to that section;
//   - a mermaid block becomes an element the page draws in the browser.
//
// It runs as part of `astro dev` and `astro build` (see docsSync below), and by hand:
//
//     node scripts/sync-docs.mjs            write the pages
//     node scripts/sync-docs.mjs --reviewed record that the hand-written pages match their sources

import { createHash } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import GithubSlugger from 'github-slugger';
import { branch, generated, handWritten, repoUrl } from '../sources.mjs';

const siteDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const repoDir = path.resolve(siteDir, '..');
const docsDir = path.join(siteDir, 'src/content/docs');
const reviewedFile = path.join(siteDir, 'reviewed.json');

const read = (rel) => {
	const file = path.join(repoDir, rel);
	if (!fs.existsSync(file)) throw new Error(`site: ${rel} is named in site/sources.mjs and does not exist`);
	return fs.readFileSync(file, 'utf8');
};

// ---- Markdown, by lines -----------------------------------------------------------------------

/** Each line with whether it is inside a fenced code block (the fences included). */
function lines(md) {
	const out = [];
	let fence = null;
	for (const text of md.split('\n')) {
		const m = /^ {0,3}(`{3,}|~{3,})(.*)$/.exec(text);
		if (fence) {
			out.push({ text, code: true });
			if (m && m[1][0] === fence[0] && m[1].length >= fence.length && m[2].trim() === '') fence = null;
		} else if (m) {
			fence = m[1];
			out.push({ text, code: true, opens: m[2].trim() });
		} else {
			out.push({ text, code: false });
		}
	}
	return out;
}

const headingOf = (line) => {
	if (line.code) return null;
	const m = /^(#{1,6})\s+(.*?)\s*#*\s*$/.exec(line.text);
	return m ? { level: m[1].length, text: m[2] } : null;
};

/** The file without its first heading, which is the page's title in the site. */
function withoutTitle(md, rel) {
	const all = lines(md);
	const at = all.findIndex((l) => headingOf(l)?.level === 1);
	if (at < 0) throw new Error(`site: ${rel} has no "# " heading`);
	// What stands before the title (the README's logo) is not part of the page either.
	return all
		.slice(at + 1)
		.map((l) => l.text)
		.join('\n');
}

/** One section, without its heading, its own sub-headings moved up to start at "##". */
function section(md, name, rel) {
	const all = lines(md);
	const at = all.findIndex((l) => headingOf(l)?.text === name);
	if (at < 0) throw new Error(`site: ${rel} has no section "${name}" (named in site/sources.mjs)`);
	const level = headingOf(all[at]).level;
	let end = all.length;
	for (let i = at + 1; i < all.length; i++) {
		const h = headingOf(all[i]);
		if (h && h.level <= level) {
			end = i;
			break;
		}
	}
	return all
		.slice(at + 1, end)
		.map((l) => {
			const h = headingOf(l);
			return h ? '#'.repeat(Math.max(2, h.level - level + 1)) + ' ' + h.text : l.text;
		})
		.join('\n');
}

/** The text of a heading as a reader sees it, for its anchor. */
const plain = (text) =>
	text
		.replace(/`([^`]*)`/g, '$1')
		.replace(/\[([^\]]*)\]\([^)]*\)/g, '$1')
		.replace(/[*_]/g, '');

/** Section numbers of a document ("4.1") and the anchors of their headings. */
function numberedAnchors(md) {
	const slugger = new GithubSlugger();
	const anchors = new Map();
	for (const line of lines(md)) {
		const h = headingOf(line);
		if (!h || h.level === 1) continue;
		const slug = slugger.slug(plain(h.text));
		const m = /^(\d+(?:\.\d+)*)\.?\s/.exec(h.text);
		if (m) anchors.set(m[1], slug);
	}
	return anchors;
}

// ---- Go string constants ----------------------------------------------------------------------

/** The value of `const <name> = ...` in a Go file: string literals joined by "+". */
function goConst(rel, name) {
	const src = read(rel);
	const start = new RegExp(`(?:^|\\n)\\s*(?:const|var)?\\s*${name}\\s*=\\s*`).exec(src);
	if (!start) throw new Error(`site: ${rel} has no constant "${name}" (named in site/sources.mjs)`);
	let i = start.index + start[0].length;
	let value = '';
	for (;;) {
		if (src[i] === '`') {
			const end = src.indexOf('`', i + 1);
			value += src.slice(i + 1, end);
			i = end + 1;
		} else if (src[i] === '"') {
			const m = /^"(?:[^"\\\n]|\\.)*"/.exec(src.slice(i));
			value += JSON.parse(m[0]);
			i += m[0].length;
		} else {
			// Another constant, such as statedir.EnvVar: looked up in its package.
			const m = /^([A-Za-z_]\w*)\.([A-Za-z_]\w*)/.exec(src.slice(i));
			if (!m) throw new Error(`site: cannot read the value of "${name}" in ${rel}`);
			value += goPackageConst(m[1], m[2], rel);
			i += m[0].length;
		}
		const more = /^[ \t]*\+\s*/.exec(src.slice(i));
		if (!more) return value;
		i += more[0].length;
	}
}

function goPackageConst(pkg, name, from) {
	const dir = path.join(repoDir, 'internal', pkg);
	if (fs.existsSync(dir)) {
		for (const file of fs.readdirSync(dir)) {
			if (!file.endsWith('.go') || file.endsWith('_test.go')) continue;
			const m = new RegExp(`\\b${name}\\s*=\\s*"([^"\\\\]*)"`).exec(fs.readFileSync(path.join(dir, file), 'utf8'));
			if (m) return m[1];
		}
	}
	throw new Error(`site: ${from} uses ${pkg}.${name}, which was not found as a string constant in internal/${pkg}`);
}

const escapeText = (s) => s.replace(/([\\`*_~\[\]|])/g, '\\$1').replace(/</g, '&lt;').replace(/>/g, '&gt;');

/**
 * A help topic as Markdown. A topic is plain text laid out for a terminal: headings at the left
 * edge, and under each an indented paragraph or a list of terms with their explanations in a
 * second column. Anything else is kept as it is, in a code block.
 */
function topicToMarkdown(text, warn) {
	const src = text.replace(/\s+$/, '').split('\n');
	const out = [];
	let i = 0;
	const blank = (l) => l === undefined || l.trim() === '';
	while (i < src.length) {
		if (blank(src[i])) {
			i++;
			continue;
		}
		const block = [];
		while (i < src.length && !blank(src[i])) block.push(src[i++]);
		// A single line at the left edge is a heading, with or without its text right under it.
		if (!block[0].startsWith(' ') && (block.length === 1 || block[1].startsWith(' '))) {
			out.push('## ' + escapeText(block.shift()), '');
			if (block.length === 0) continue;
		}
		const indent = Math.min(...block.map((l) => l.length - l.trimStart().length));
		const body = block.map((l) => l.slice(indent));
		const rows = termRows(body);
		if (rows) {
			out.push('| | |', '|---|---|');
			for (const [term, what] of rows) {
				const shown = /^[~/.]|^groundstop\b/.test(term) ? '`' + term + '`' : '**' + escapeText(term) + '**';
				out.push(`| ${shown} | ${escapeText(what)} |`);
			}
		} else if (body.every((l) => !l.startsWith(' '))) {
			out.push(escapeText(body.join('\n')));
		} else {
			warn(`a block of a help topic did not fit a paragraph or a list of terms, and is shown as it is: "${body[0].trim()}"`);
			out.push('```text', ...body, '```');
		}
		out.push('');
	}
	return out.join('\n');
}

/** Lines of "term   explanation", the explanation always starting in the same column. */
function termRows(body) {
	const first = /^(\S(?:.*?\S)?) {2,}(?=\S)/.exec(body[0]);
	if (!first) return null;
	const column = first[0].length;
	const rows = [];
	for (const line of body) {
		const lead = line.length - line.trimStart().length;
		if (lead >= column) {
			if (rows.length === 0) return null;
			rows[rows.length - 1][1] += ' ' + line.trim();
		} else if (lead === 0 && line.length > column && line[column] !== ' ' && /^ {2,}$/.test(line.slice(line.slice(0, column).trimEnd().length, column))) {
			rows.push([line.slice(0, column).trimEnd(), line.slice(column).trim()]);
		} else {
			return null;
		}
	}
	return rows;
}

// ---- Links ------------------------------------------------------------------------------------

/** Files of the repository that are a whole page of the site, and that page's slug. */
const pageOfFile = new Map();
const titleOfFile = new Map();
for (const page of generated) {
	if (page.parts.length === 1 && page.parts[0].md && !page.parts[0].section) {
		pageOfFile.set(page.parts[0].md, page.slug);
		titleOfFile.set(page.parts[0].md, page.title);
	}
}

/** A link from one page of the site to another, relative, so that it works under any base path. */
function relativeUrl(fromSlug, toSlug, hash = '') {
	if (fromSlug === toSlug) return hash || './';
	const up = '../'.repeat(fromSlug.split('/').length);
	return up + toSlug + '/' + hash;
}

function rewrite(md, { from, slug, own, spec, warn }) {
	const dir = path.posix.dirname(from);
	const link = (target) => {
		if (/^([a-z][a-z0-9+.-]*:|#|\/)/i.test(target)) return target;
		const [file, hash = ''] = target.split(/(?=#)/);
		const rel = path.posix.normalize(path.posix.join(dir, file));
		if (rel.startsWith('..')) {
			warn(`${from} links outside the repository: ${target}`);
			return target;
		}
		const clean = rel.replace(/\/$/, '');
		if (pageOfFile.has(clean)) return relativeUrl(slug, pageOfFile.get(clean), hash);
		const full = path.join(repoDir, clean);
		if (!fs.existsSync(full)) {
			warn(`${from} links to ${target}, which does not exist`);
			return target;
		}
		const kind = fs.statSync(full).isDirectory() ? 'tree' : 'blob';
		return `${repoUrl}/${kind}/${branch}/${clean}${hash}`;
	};
	const specUrl = (n) => (spec.has(n) ? relativeUrl(slug, 'reference/spec', '#' + spec.get(n)) : null);
	const ownUrl = (n) => (own.has(n) ? '#' + own.get(n) : null);
	// A list of section numbers: "7", "12 and 14", "3.1, 3.3 and 18".
	const numbers = (prefix, list, url) => {
		let first = true;
		return (
			(url(list.match(/\d+(?:\.\d+)*/)[0]) ? '' : prefix) +
			list.replace(/\d+(?:\.\d+)*/g, (n) => {
				const to = url(n);
				const label = first && to ? prefix + n : n;
				first = false;
				return to ? `[${label}](${to})` : label;
			})
		);
	};
	const list = String.raw`\d+(?:\.\d+)*(?:(?:, | and |, and )\d+(?:\.\d+)*)*`;
	const scan = new RegExp(
		[
			String.raw`(?<code>(?<ticks>\`+)(?:(?!\n\s*\n)[\s\S])*?\k<ticks>(?!\`))`,
			String.raw`(?<link>\[(?<label>[^\]\n]*(?:\n[^\]\n]*)?)\]\((?<target>[^)\s]+)\))`,
			String.raw`(?<specref>\bSPEC (?:sections? )?)(?<speclist>${list})`,
			String.raw`(?<ownref>\bsections? )(?<ownlist>${list})`,
		].join('|'),
		'g'
	);
	const out = [];
	let chunk = [];
	const flush = () => {
		if (chunk.length === 0) return;
		out.push(
			chunk.join('\n').replace(scan, (match, ...args) => {
				const g = args.at(-1);
				if (g.code) return match;
				if (g.link) return `[${g.label}](${link(g.target)})`;
				if (g.specref) return numbers(g.specref, g.speclist, specUrl);
				return numbers(g.ownref, g.ownlist, slug === 'reference/spec' ? (n) => (spec.has(n) ? '#' + spec.get(n) : null) : ownUrl);
			})
		);
		chunk = [];
	};
	for (const line of lines(md)) {
		// Code blocks and headings stay as they are.
		if (line.code || headingOf(line)) {
			flush();
			out.push(line.text);
		} else {
			chunk.push(line.text);
		}
	}
	flush();
	return out.join('\n');
}

/** A mermaid block becomes an element that src/components/MarkdownContent.astro draws. */
function mermaid(md) {
	const out = [];
	let open = false;
	for (const line of lines(md)) {
		if (line.code && line.opens === 'mermaid') {
			open = true;
			out.push('<pre class="mermaid">');
		} else if (open && line.code && /^ {0,3}(`{3,}|~{3,})\s*$/.test(line.text)) {
			open = false;
			out.push('</pre>');
		} else if (open) {
			out.push(line.text.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;'));
		} else {
			out.push(line.text);
		}
	}
	return out.join('\n');
}

// ---- Pages ------------------------------------------------------------------------------------

function build(page, spec, warn) {
	const body = [];
	const sources = new Set();
	for (const part of page.parts) {
		let md;
		let from = 'site/sources.mjs';
		if (part.text) {
			md = part.text;
			from = 'README.md'; // glue is written with links as the README would write them
		} else if (part.md) {
			from = part.md;
			sources.add(part.section ? `${part.md}, section "${part.section}"` : part.md);
			const src = read(part.md);
			md = part.section ? section(src, part.section, part.md) : withoutTitle(src, part.md);
		} else if (part.go) {
			sources.add(`${part.go} (${part.const})`);
			const value = goConst(part.go, part.const);
			if (part.as === 'code') {
				body.push('```text\n' + value.replace(/\s+$/, '') + '\n```');
				continue;
			}
			// A topic names the docs by their path; in the site that is a link.
			md = topicToMarkdown(value, warn).replace(/\bdocs\/[\w-]+\.md\b/g, (file) => (pageOfFile.has(file) ? `[${titleOfFile.get(file)}](${file})` : file));
			from = 'README.md';
		}
		const own = part.md && !part.section ? numberedAnchors(read(part.md)) : new Map();
		body.push(mermaid(rewrite(md.trim(), { from, slug: page.slug, own, spec, warn })));
	}
	const front = ['---', `title: ${JSON.stringify(page.title)}`, `description: ${JSON.stringify(page.description)}`, `slug: ${page.slug}`];
	if (page.sidebar) front.push('sidebar:', `  label: ${JSON.stringify(page.sidebar)}`);
	front.push('---', '');
	const note = `<!-- Generated by site/scripts/sync-docs.mjs from ${[...sources].join(' and ')}. Edit the source, not this file. -->`;
	return front.join('\n') + note + '\n\n' + body.join('\n\n') + '\n';
}

function removeGenerated(dir) {
	if (!fs.existsSync(dir)) return;
	for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
		const full = path.join(dir, entry.name);
		if (entry.isDirectory()) removeGenerated(full);
		else if (entry.name.endsWith('.gen.md')) fs.rmSync(full);
	}
}

/** The text a hand-written page was written against: a file, one section of it, or a Go constant. */
function sourceText(ref) {
	const [file, name] = ref.split('#');
	if (!name) return read(file);
	if (file.endsWith('.go')) return goConst(file, name);
	return section(read(file), name, file);
}

const digest = (text) => createHash('sha256').update(text).digest('hex').slice(0, 16);

/** Says which hand-written pages should be read again, because what they describe has changed. */
function review(warn, record) {
	const now = {};
	for (const [slug, refs] of Object.entries(handWritten)) {
		now[slug] = Object.fromEntries(refs.map((ref) => [ref, digest(sourceText(ref))]));
	}
	if (record) {
		fs.writeFileSync(reviewedFile, JSON.stringify(now, null, '\t') + '\n');
		return [];
	}
	const then = fs.existsSync(reviewedFile) ? JSON.parse(fs.readFileSync(reviewedFile, 'utf8')) : {};
	const stale = [];
	for (const [slug, refs] of Object.entries(now)) {
		const changed = Object.keys(refs).filter((ref) => then[slug]?.[ref] !== refs[ref]);
		if (changed.length) stale.push({ slug, changed });
	}
	for (const { slug, changed } of stale) {
		warn(`the hand-written page "${slug}" may be out of date: ${changed.join(', ')} changed since it was last reviewed`);
	}
	return stale;
}

/** Every file the generated pages are made from, for the dev server to watch. */
export function watched() {
	const files = new Set();
	for (const page of generated) for (const part of page.parts) if (part.md || part.go) files.add(path.join(repoDir, part.md ?? part.go));
	files.add(path.join(repoDir, 'assets/favicon.svg'));
	return [...files];
}

export function sync({ log = console.log, record = false } = {}) {
	const warnings = [];
	const warn = (message) => {
		warnings.push(message);
		log('warning: ' + message);
	};
	const spec = numberedAnchors(read('docs/SPEC.md'));
	removeGenerated(docsDir);
	for (const page of generated) {
		const file = path.join(docsDir, page.slug + '.gen.md');
		fs.mkdirSync(path.dirname(file), { recursive: true });
		fs.writeFileSync(file, build(page, spec, warn));
	}
	// The site's icon is the repository's.
	fs.mkdirSync(path.join(siteDir, 'public'), { recursive: true });
	fs.copyFileSync(path.join(repoDir, 'assets/favicon.svg'), path.join(siteDir, 'public/favicon.svg'));
	const stale = review(warn, record);
	log(`${generated.length} pages written from the repository's files${record ? '; reviewed.json updated' : ''}`);
	return { warnings, stale };
}

/** The Astro integration: write the pages before Astro reads them, and again when a source changes. */
export function docsSync() {
	return {
		name: 'groundstop-docs-sync',
		hooks: {
			'astro:config:setup': ({ logger }) => {
				sync({ log: (m) => (m.startsWith('warning: ') ? logger.warn(m.slice(9)) : logger.info(m)) });
			},
			'astro:server:setup': ({ server, logger }) => {
				const files = watched();
				server.watcher.add(files);
				server.watcher.on('change', (file) => {
					if (!files.includes(file)) return;
					try {
						sync({ log: (m) => (m.startsWith('warning: ') ? logger.warn(m.slice(9)) : logger.info(m)) });
					} catch (error) {
						logger.error(error.message);
					}
				});
			},
		},
	};
}

if (process.argv[1] && path.resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
	sync({ record: process.argv.includes('--reviewed') });
}
