---
name: browser-check
description: Open a web page, game or 3D scene in {{if .Host}}a{{else}}the sandbox's{{end}} headless browser, replay key presses and clicks, take screenshots and get a short report of errors (with file:line), WebGL, frame rate, blank or dark screens, overflow and broken images. Use after every change to HTML, CSS or JavaScript, before saying a page works, and to judge how something looks.
---

# browser-check

The checker is your eyes. Run it instead of guessing whether a page works.

```bash
{{.Pagecheck}} index.html
{{.Pagecheck}} game/index.html --shot start@3 --key "ArrowUp:1500@3.5" --shot moved@6
{{.Pagecheck}} http://localhost:5173/ --size 390x844      # a dev server you started
{{.Pagecheck}} --help
```

It serves the folder over http with caching off, opens the page, follows the timeline you give, prints a report and exits. It never blocks, so you need no server of your own for plain files.
{{- if .Host}} It drives the Mac's Google Chrome headless, with the GPU, in a window nobody sees: the user's own browser windows are not touched.{{end}}

| Option | Use |
|---|---|
| `--shot NAME@S` | Screenshot `.shots/NAME.png` S seconds after load. Repeat it. Default `page@3`. |
| `--key "KEY:MS@S"` | Hold a key (`w`, `ArrowUp`, `Space`, `Shift`, `Enter`) for MS milliseconds from S seconds. |
| `--click "SELECTOR@S"` | Click the first element matching a CSS selector. |
| `--run "JS@S"` | Run JavaScript in the page, for example to start a level or move the camera. |
| `--eval "JS"` | Print the result of an expression at the end, for example a debug object's state. |
| `--size WxH` | Window size; `390x844` is a phone. |
| `--full` | Whole-page screenshots. |

## Reading the report

- `ERRORS: none` and exit code 0 means nothing was detected. It does not prove the design is good.
- An error with `(at main.js:120:7)` gives the exact place. Read those lines before editing.
- `LOOKS BLANK` or `VERY DARK` on a WebGL page usually means: an exception stopped the script, no light reaches a lit material, the camera is inside or facing away from everything, or nothing calls render.
- `horizontal overflow` names the elements that stick out. Fix their width; do not hide the overflow on body.
- `HTTP 404` means a wrong path. Paths are relative to the HTML file.
{{- if .Host}}
- WebGL is drawn by the Mac's GPU here, so the frame rate is close to what the user will see. A low one is worth fixing.
{{- else}}
- WebGL is drawn in software here: 1-10 fps is normal and says nothing about speed on the user's Mac. Wait a few seconds before screenshots of heavy scenes.
{{- end}}

## Looking at the result

Numbers are not a look. If you can read images, `read` the PNG after any visual change and compare it with what was asked: is the subject visible and centred, are colours and light believable, is text readable, does anything overlap? Write down the two worst problems you see and fix the worst one next.

If you cannot read images, rely on the brightness, contrast and colourfulness numbers: a change that should brighten a scene should raise brightness.

## Rules

- Run the check before telling anyone something works, and quote its ERRORS line.
- Fix the first error first, then run the check again.
- Keep screenshots in `.shots/`; name them after what they show (`menu`, `level1-start`, `night`).
{{- if .Host}}
- Do not open pages in the user's browser (`open index.html`) to check them, and do not take screenshots of the user's screen (`screencapture`): the checker is headless and sees only the page.
- A dev server you start holds a real port on the user's Mac: pick a free one, start it with `job_start`, and stop it with `job_stop` when the check is done.
- If the checker says playwright-core or Chrome is missing, it prints the command that installs it. Ask the user before running it; do not install other browsers.
{{- else}}
- Do not install other browsers or Playwright's own downloads: they cannot run on this Linux.
{{- end}}
