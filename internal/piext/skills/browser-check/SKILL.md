---
name: browser-check
description: Open a web page, game or 3D scene in the sandbox's headless browser, replay key presses and clicks, take screenshots and get a short report of errors (with file:line), WebGL, frame rate, blank or dark screens, overflow and broken images. Use after every change to HTML, CSS or JavaScript, before saying a page works, and to judge how something looks.
---

# browser-check

The checker is your eyes. Run it instead of guessing whether a page works.

```bash
node /usr/local/lib/groundstop/pagecheck.mjs index.html
node /usr/local/lib/groundstop/pagecheck.mjs game/index.html --shot start@3 --key "ArrowUp:1500@3.5" --shot moved@6
node /usr/local/lib/groundstop/pagecheck.mjs http://localhost:5173/ --size 390x844      # a dev server you started
node /usr/local/lib/groundstop/pagecheck.mjs --help
```

It serves the folder over http with caching off, opens the page, follows the timeline you give, prints a report and exits. It never blocks, so you need no server of your own for plain files.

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
- WebGL is drawn in software here: 1-10 fps is normal and says nothing about speed on the user's Mac. Wait a few seconds before screenshots of heavy scenes.

## Looking at the result

Numbers are not a look. If you can read images, `read` the PNG after any visual change and compare it with what was asked: is the subject visible and centred, are colours and light believable, is text readable, does anything overlap? Write down the two worst problems you see and fix the worst one next.

If you cannot read images, rely on the brightness, contrast and colourfulness numbers: a change that should brighten a scene should raise brightness.

## Rules

- Run the check before telling anyone something works, and quote its ERRORS line.
- Fix the first error first, then run the check again.
- Keep screenshots in `.shots/`; name them after what they show (`menu`, `level1-start`, `night`).
- Do not install other browsers or Playwright's own downloads: they cannot run on this Linux.
