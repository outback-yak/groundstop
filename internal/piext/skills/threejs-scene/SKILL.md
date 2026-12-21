---
name: threejs-scene
description: Build interactive 3D scenes, games and environments in the browser with three.js as ES modules with an import map and no build step. Use for any 3D, WebGL, three.js, game world, flight or driving simulator, product viewer, landscape or animated 3D background.
---

# threejs-scene

## Find the three.js you have

{{if .Host}}Use the copy in the project, so the page works the way the user's other pages do:{{else}}The sandbox may have no internet, so use the copy in the project:{{end}}

```bash
find . -name three.module.js -not -path '*/.cache/*' | head     # where three.js is
find . -name three.core.js -not -path '*/.cache/*' -exec grep -o "REVISION = '[0-9]*'" {} +   # which version
ls <three folder>/examples/jsm/ <three folder>/addons/ 2>/dev/null  # the addons that really exist
```

Point the import map at what you found (paths relative to the page). For an npm-style copy:

```html
<script type="importmap">{ "imports": { "three": "./node_modules/three/build/three.module.js", "three/addons/": "./node_modules/three/examples/jsm/" } }</script>
```

{{if .Host}}If the project has no copy, ask the user before adding one (`npm install three`), and do not link a CDN unless they want one. {{end}}Only import an addon after `ls` shows the file. Before using an API you have not used in this project, read `references/pitfalls.md`; it lists what recent versions changed that older examples get wrong.

## Order of work

Use the small-steps skill, and check every step with the browser-check skill.

1. Renderer, camera, resize handling, an animation loop (`renderer.setAnimationLoop`). One test cube. Check: no errors, cube visible.
2. Sky colour or the `Sky` addon, fog, ground, a sun and a fill light. Check the screenshot is not dark.
3. The main subject from simple shapes, then real geometry grouped in `THREE.Group`.
4. Repetition (trees, rocks, buildings, clouds) with `InstancedMesh`, placed with a seeded random generator so screenshots are comparable.
5. Interaction and gameplay: keyboard, pointer, `Raycaster`, a small HUD in HTML over the canvas.
6. Polish: colour palette, fog distance, shadows, post-processing only if it helps.

Expose a debug hook for checks, for example `window.game = { state(), setTime(h), teleport(x, y, z) }`, so the checker can `--run` and `--eval` against it.

## Rules

- Units are metres. Camera `near` 0.1 to 1; `far` just past the fog.
- `MeshStandardMaterial` needs light; a black object means no light reaches it.
- Cap pixel ratio at 2 and shadow maps at 2048. One shadow-casting light.
- Many identical objects: `InstancedMesh`. Many different static meshes: `mergeGeometries` from `three/addons/utils/BufferGeometryUtils.js`.
- Procedural textures: draw on a 2D canvas and wrap it in `THREE.CanvasTexture` with `colorSpace = THREE.SRGBColorSpace`. Do not invent texture or model URLs.
- Split code into modules once a file passes about 600 lines.
{{- if .Host}}
- The checker draws WebGL with the Mac's GPU, so its frame rate is close to what the user will see. Below about 50 fps, find what is slow before adding more.
{{- else}}
- WebGL here is drawn in software (a few fps). Do not lower quality to make the sandbox faster; the user's Mac has a GPU. Offer a quality setting instead.
{{- end}}
