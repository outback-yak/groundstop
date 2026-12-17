// The Groundstop documentation site: Astro Starlight, built to static files.
//
// SITE_URL and SITE_BASE say where it will be served, when that is known:
//   SITE_URL=https://example.org SITE_BASE=/groundstop npm run build
// Without them the site builds for the root of any host. Links between pages are relative,
// so they hold under any base path.

import { satteri } from '@astrojs/markdown-satteri';
import starlight from '@astrojs/starlight';
import { defineConfig } from 'astro/config';
import { docsSync } from './scripts/sync-docs.mjs';
import { repoUrl } from './sources.mjs';

export default defineConfig({
	site: process.env.SITE_URL || undefined,
	base: process.env.SITE_BASE || undefined,
	trailingSlash: 'always',
	markdown: {
		// The docs are written for GitHub, which leaves "--flag" and quotes as typed.
		processor: satteri({ features: { smartPunctuation: false } }),
	},
	// The logo is the repository's, one folder up.
	vite: { server: { fs: { allow: ['..'] } } },
	integrations: [
		// Writes the pages that come from README.md, docs/ and the help texts. Before Starlight.
		docsSync(),
		starlight({
			title: 'Groundstop',
			description: 'Groundstop runs a coding agent inside a virtual machine on your own computer.',
			logo: {
				light: '../assets/lockup-on-light.svg',
				dark: '../assets/lockup-on-dark.svg',
				alt: 'Groundstop',
				replacesTitle: true,
			},
			favicon: '/favicon.svg',
			social: [{ icon: 'github', label: 'GitHub', href: repoUrl }],
			customCss: ['./src/styles/groundstop.css'],
			components: {
				// Adds the drawing of mermaid diagrams to Starlight's own component.
				MarkdownContent: './src/components/MarkdownContent.astro',
			},
			tableOfContents: { minHeadingLevel: 2, maxHeadingLevel: 3 },
			sidebar: [
				{ label: 'Start here', items: ['start/requirements', 'start/first-sandbox'] },
				{
					label: 'Concepts',
					items: ['concepts/tour', 'concepts/architecture', 'concepts/threat-model', 'concepts/security'],
				},
				{
					label: 'Guides',
					items: [
						'guides/sandbox-file',
						'guides/your-own-model',
						'guides/instructions-and-skills',
						'guides/base-disk',
						'guides/troubleshooting',
					],
				},
				{
					label: 'Reference',
					items: ['reference/cli', 'reference/setup', 'reference/models', 'reference/spec', 'reference/api'],
				},
			],
		}),
	],
});
