# The Groundstop documentation site

A small [Astro Starlight](https://starlight.astro.build) project that turns the repository's
Markdown into a public site: getting started, concepts, guides and reference, with search. It
builds to static files in `dist/`. It is not part of the `groundstop` binary, and the web app
does not use it.

## Build and preview

You need Node 22 (22.23.4 or newer) and npm. Nothing else: no Go, and no running Groundstop.

```bash
npm install
```

```bash
npm run dev
```

`dev` serves the site at `http://localhost:4321` and shows a change to a page, or to
`README.md`, `docs/` and the help texts, as you save it. Search works only in a build:

```bash
npm run build
```

```bash
npm run preview
```

`build` writes `dist/`, then checks it (below) and prints the pages and the size. `preview`
serves `dist/` as a host would.

| Command | What it does |
|---|---|
| `npm run dev` | Serve the site while you write. |
| `npm run build` | Build `dist/` and check it. Fails when a link is broken. |
| `npm run preview` | Serve the last build. |
| `npm run check` | Check the last build again, without building. |
| `npm run sync` | Only write the generated pages (the build and `dev` do this themselves). |
| `npm run reviewed` | Record that the hand-written pages match their sources (below). |

## Where the pages come from

The repository's Markdown stays the only copy of what it says. Two kinds of page:

**Generated pages** are written from the repository's files every time the site is built or
served, by `scripts/sync-docs.mjs`. They are named `*.gen.md`, git ignores them, and editing
one is pointless: edit its source. `sources.mjs` is the list.

| Page | Made from |
|---|---|
| Start here: Requirements | `README.md`, section "Requirements" |
| Concepts: A two-minute tour | `tourText` in `internal/cli/topics.go`, the text of `groundstop help tour` |
| Concepts: Architecture | `docs/ARCHITECTURE.md` |
| Concepts: Threat model | `docs/THREAT-MODEL.md` |
| Concepts: Security reports | `SECURITY.md` |
| Reference: Command line | `README.md`, section "Every day", and `usage` in `internal/cli/cli.go`, the text of `groundstop help` |
| Reference: How setup works | `docs/ONBOARDING.md` |
| Reference: Models | `docs/MODELS.md` |
| Reference: Specification | `docs/SPEC.md` |
| Reference: API | `docs/API.md` |

The script copies the text as it is and changes three things:

- the file's first heading becomes the page's title;
- a link to another file of the repository becomes a link to that file's page, or to the file
  on GitHub when it has no page (`docs/research/` has none); "SPEC section 7", "SPEC 6.4" and,
  inside a document with numbered sections, "section 7" become links to that section;
- a `mermaid` block becomes a diagram the page draws in the browser.

**Hand-written pages** are ordinary files in `src/content/docs`: the home page, "Your first
sandbox", and the five guides. They say how to do one thing each and link to the generated pages
for the figures and the full tables, so that little in them can go out of date. For what can:
`sources.mjs` names the sections each one was written against, and `reviewed.json` holds a
checksum of each of those sections. When a section changes, the build warns:

```text
the hand-written page "guides/base-disk" may be out of date: internal/cli/cli.go#imageUsage changed since it was last reviewed
```

Read the page against the change, correct it, and record that you did:

```bash
npm run reviewed
```

## Adding a page

- **From a file of the repository:** add an entry to `generated` in `sources.mjs`, and its slug
  to the sidebar in `astro.config.mjs`.
- **Hand-written:** add a `.md` file under `src/content/docs`, its slug to the sidebar, and what
  it was written against to `handWritten` in `sources.mjs`. Link to other pages with relative
  links that end in a slash (`../sandbox-file/`), so that the site works under any base path.

## What the build checks

`scripts/check-site.mjs` reads the files in `dist/` and fails the build unless:

- every link between pages leads to a page that exists, and its `#anchor` to a heading there;
- every script, style sheet, image and font comes from the site itself;
- the search index is there and holds every page.

The site loads nothing from another host: no analytics, no fonts, no scripts. The search is
[Pagefind](https://pagefind.app), an index in static files that the reader's browser searches.
The fonts are the reader's system fonts. The diagram on the Architecture page is drawn by
mermaid, which is part of the build and fetched only by a page that has a diagram.

## Publishing

Nothing publishes the site yet. `dist/` can be served by any static host. Say where it will
live when you build, if it is not the root of a host:

```bash
SITE_URL=https://example.org SITE_BASE=/groundstop npm run build
```

`SITE_URL` also turns on the sitemap. The workflow in `.github/workflows/site.yml` builds and
checks the site on every change to it or to its sources, and publishes nothing.

Links to files that are not pages go to `repoUrl` in `sources.mjs`, the repository's address on
GitHub.

## Layout

| Path | What |
|---|---|
| `sources.mjs` | Which pages are generated from what, and what the hand-written ones were written against. |
| `scripts/sync-docs.mjs` | Writes the generated pages. Also the Astro integration that runs it. |
| `scripts/check-site.mjs` | Checks a build. |
| `reviewed.json` | Checksums of the sections the hand-written pages were last read against. |
| `astro.config.mjs` | The site's settings and its sidebar. |
| `src/content/docs/` | The hand-written pages, and after a build the generated ones beside them. |
| `src/components/MarkdownContent.astro` | Starlight's component, plus the drawing of diagrams. |
| `src/styles/groundstop.css` | Groundstop's colours on Starlight. |

The logo and the icon are the repository's own, from `assets/`.
