// What the site is made of.
//
// `generated` pages are written by scripts/sync-docs.mjs from files of the repository, every
// time the site is built or served. They are never committed: the repository's Markdown stays the
// only copy. `handWritten` pages are ordinary files in src/content/docs; the list says which
// parts of the repository each one was written against, so that the build can say when one of
// those parts has changed since the page was last read against it (reviewed.json).
//
// A part of a page is one of:
//   { md: 'docs/SPEC.md' }                       a whole Markdown file, without its first heading
//   { md: 'README.md', section: 'Every day' }    one section of it, without its heading
//   { go: 'internal/cli/cli.go', const: 'usage', as: 'code' }    a Go string constant, as it is
//   { go: 'internal/cli/topics.go', const: 'tourText', as: 'topic' }   a help topic, as Markdown
//   { text: '## A heading' }                      a line of glue, written here

/** Where files that are not pages of the site are linked to. */
export const repoUrl = 'https://github.com/outback-yak/groundstop';
export const branch = 'main';

export const generated = [
	{
		slug: 'start/requirements',
		title: 'Requirements',
		description: 'What Groundstop needs: a Mac with Apple silicon and 24 GB of memory or more, which model suits which Mac, and memory for the model and the sandboxes together.',
		parts: [
			{ text: '## Which Mac?' },
			{ md: 'README.md', section: 'Which Mac?' },
			{ text: '## What you need' },
			{ md: 'README.md', section: 'Requirements' },
		],
	},
	{
		slug: 'concepts/tour',
		title: 'A two-minute tour',
		description: 'What Groundstop is for, its parts, and what crosses the line between a sandbox and your computer.',
		parts: [
			{ text: 'This is what `groundstop help tour` prints, and what `groundstop setup` shows while the first model downloads.' },
			{ go: 'internal/cli/topics.go', const: 'tourText', as: 'topic' },
		],
	},
	{
		slug: 'concepts/architecture',
		title: 'Architecture',
		description: 'Which processes there are, what runs on the host and what in the guest, where state is kept, how a request is decided and how files come back.',
		parts: [{ md: 'docs/ARCHITECTURE.md' }],
	},
	{
		slug: 'concepts/threat-model',
		title: 'Threat model',
		description: 'What Groundstop defends against, what it does not, and the evidence so far.',
		parts: [{ md: 'docs/THREAT-MODEL.md' }],
	},
	{
		slug: 'concepts/security',
		title: 'Reporting a security problem',
		sidebar: 'Security reports',
		description: 'How to report a way through Groundstop, what counts, and what does not.',
		parts: [{ md: 'SECURITY.md' }],
	},
	{
		slug: 'reference/cli',
		title: 'Command line',
		description: 'Every groundstop command: the everyday ones with what they do, and the full list as groundstop help prints it.',
		parts: [
			{ md: 'README.md', section: 'Every day' },
			{ text: '## Every command\n\nWhat `groundstop help` prints. `groundstop help <command>` has the arguments of one command, and section 12 of the [specification](docs/SPEC.md) is the contract.' },
			{ go: 'internal/cli/cli.go', const: 'usage', as: 'code' },
		],
	},
	{
		slug: 'reference/spec',
		title: 'Specification',
		description: 'The contract: the sandbox file, what crosses the sandbox boundary and how, the command line and the API.',
		parts: [{ md: 'docs/SPEC.md' }],
	},
	{
		slug: 'reference/api',
		title: 'API',
		description: "The daemon's HTTP and JSON API over its Unix socket, route by route.",
		parts: [{ md: 'docs/API.md' }],
	},
	{
		slug: 'reference/models',
		title: 'Models',
		description: 'Recipes, runtimes, downloads, which model a sandbox uses, and what each built-in model needs.',
		parts: [{ md: 'docs/MODELS.md' }],
	},
	{
		slug: 'reference/setup',
		title: 'How setup works',
		description: 'The steps of groundstop setup, its flags, how it picks a model, and why it is built this way.',
		parts: [{ md: 'docs/ONBOARDING.md' }],
	},
];

/** Hand-written pages, and what each was written against: a file, `file#Section heading`, or `file.go#constName`. */
export const handWritten = {
	index: ['README.md#Requirements', 'README.md#Not built yet'],
	'start/first-sandbox': ['README.md#Quick start', 'docs/ONBOARDING.md#The steps', 'internal/onboard/report.go#FirstTask'],
	'guides/sandbox-file': [
		'internal/cli/topics.go#extendText',
		'docs/SPEC.md#4. The sandbox file',
		'docs/SPEC.md#7. Network',
		'docs/SPEC.md#18. What this implementation does not do yet',
	],
	'guides/your-own-model': [
		'internal/cli/topics.go#extendText',
		'docs/MODELS.md#Getting a model',
		'docs/MODELS.md#Adding a model from Hugging Face',
		'docs/MODELS.md#Checking a model',
		'docs/MODELS.md#Which model a sandbox uses',
		'docs/MODELS.md#Recipes and providers',
		'docs/MODELS.md#A smaller Mac',
	],
	'guides/instructions-and-skills': [
		'internal/cli/topics.go#extendText',
		'docs/SPEC.md#9.3 Long tasks: project instructions, skills and a deadline',
		'docs/SPEC.md#6.4 Protected paths',
	],
	'guides/base-disk': ['internal/cli/topics.go#extendText', 'internal/cli/cli.go#imageUsage', 'README.md#Real sandboxes: the `gondolin` driver'],
	'guides/troubleshooting': ['docs/ONBOARDING.md#When something is broken', 'README.md#Every day', 'docs/SPEC.md#12. Command line'],
};
