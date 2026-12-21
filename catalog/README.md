# The model catalog

The models the Groundstop team has run with Groundstop on real Macs, for the Mac app's
**Models › Discover** screen. Each entry is a recipe this repository holds (a built-in one, or
one in `docs/recipes`) and what a person needs to choose it: who made it, what it is good for,
the smallest Mac it is for, and how it was checked, with what result.

| Status | Means | In the app |
|---|---|---|
| `verified` | Run with Groundstop on a Mac and passed `groundstop model check`. | **Get**: adds the recipe and downloads the model. |
| `testing` | The team is trying it. It may carry a recipe made but not yet run (say so in the recipe), or none. | Listed as being tested. With a recipe, **Try it**, which says first that nobody here has run it; without one, nothing to install. |

## Adding a model

1. Make and tune its recipe (`groundstop model add <owner/repo>`, then `model check` on a real
   Mac), and put it in `docs/recipes/<id>.toml`, or build it in.
2. Add a `[[model]]` to [models.toml](models.toml) with `recipe = "docs/recipes/<id>.toml"` (or
   `builtin = "<id>"`), `status = "verified"`, and a `[model.check]` with the date, the Mac and
   what came of it. Write only what the recipe does not say: download, memory, context, lanes,
   runtime and images are read from it.
3. `go run ./cmd/groundstop-catalog -o /tmp/catalog.json` builds it and says what is wrong.
   `go test ./internal/catalog` does the same in CI.
4. Merge to `main`. [catalog.yml](../.github/workflows/catalog.yml) publishes `catalog.json` on
   the release tagged `catalog`. Every copy of the app reads it the next time Discover opens.

A verified recipe pins every file to a commit, with its size and checksum, and says what
serving it takes (`memory`, measured): the builder refuses one that does not, because the Mac
would download files nobody here tried. Tags are a fixed list (`knownTags` in
`internal/catalog`), since the app has a word and an icon for each.

## How the app uses it

- It reads `https://github.com/outback-yak/groundstop/releases/download/catalog/catalog.json`
  (Settings can name another address), keeps the last copy it read, and carries the copy that
  was current when it was built, for a Mac that cannot reach GitHub.
- It installs a recipe through the command line, as the daemon requires: it writes the recipe's
  text to a file, checks it against the entry's `recipe_sha256`, and runs
  `groundstop model add <file> --yes --pull`. A built-in model the daemon already lists is only
  downloaded.
- A recipe that needs a runtime of the user's own (`requires`, such as `llama-next` for
  NemoChonk) says so and links the steps; the command line refuses it until that runtime exists.

What the catalog does not do yet: it is not signed beyond GitHub's HTTPS, and the app does not
tell a user when a recipe they installed has a newer version in the catalog.
