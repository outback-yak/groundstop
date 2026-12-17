# three.js pitfalls (r186 and later)

Checked against three r186 (October 2026); still true in r187. Older tutorials and older model training data get these wrong.

## Removed or renamed

| Old code | Use instead |
|---|---|
| `new THREE.Clock()` (deprecated, logs a warning) | `const timer = new THREE.Timer(); timer.connect(document);` then in the loop `timer.update(time); timer.getDelta()` |
| `THREE.PCFSoftShadowMap` (removed, falls back with a warning) | `THREE.PCFShadowMap`, or `THREE.VSMShadowMap` for softer shadows |
| `renderer.outputEncoding = THREE.sRGBEncoding` | Nothing: output is sRGB by default. For colour textures: `texture.colorSpace = THREE.SRGBColorSpace` |
| `renderer.useLegacyLights` / `physicallyCorrectLights` | Gone. Lights are physical (see below) |
| `THREE.Geometry`, `new THREE.Face3` | `THREE.BufferGeometry` with `setAttribute('position', new THREE.Float32BufferAttribute(array, 3))` |
| `BufferGeometryUtils.mergeBufferGeometries` | `mergeGeometries` |
| `examples/js/...` scripts, global `THREE` | ES modules: `import { X } from 'three/addons/.../X.js'` |

## Light intensity

Lights use physical units. Rough starting points for a scene in metres:

- `HemisphereLight(sky, ground, 1-2)` or `AmbientLight(color, 0.5-1)`
- `DirectionalLight(color, 2-4)` as the sun
- `PointLight(color, 20-200, distance, 2)`: needs far higher numbers than old examples (decay 2 is physical)
- `SpotLight(color, 50-500)`

If a point light seems to do nothing, its intensity is too low, not its colour.

## Useful addon paths (in r186 and r187; check with ls for your copy)

```js
import { OrbitControls } from 'three/addons/controls/OrbitControls.js';
import { PointerLockControls } from 'three/addons/controls/PointerLockControls.js';
import { GLTFLoader } from 'three/addons/loaders/GLTFLoader.js';
import { Sky } from 'three/addons/objects/Sky.js';
import { Water } from 'three/addons/objects/Water.js';
import { RoomEnvironment } from 'three/addons/environments/RoomEnvironment.js';
import { mergeGeometries } from 'three/addons/utils/BufferGeometryUtils.js';
import { EffectComposer } from 'three/addons/postprocessing/EffectComposer.js';
import { RenderPass } from 'three/addons/postprocessing/RenderPass.js';
import { UnrealBloomPass } from 'three/addons/postprocessing/UnrealBloomPass.js';
```

Not sure a file exists? `ls` it in your copy's `examples/jsm/` folder.

## Common mistakes

- Black screen, no errors: camera inside an object, `camera.lookAt` missing (use `controls.target` with OrbitControls), or the object is far outside the fog.
- Black objects: lit material with no light, or normals missing on custom geometry (`geometry.computeVertexNormals()`).
- Shadows missing: need all of `renderer.shadowMap.enabled`, `light.castShadow`, `mesh.castShadow`, `ground.receiveShadow`, and a shadow camera box that covers the scene.
- Flickering surfaces: two faces at the same position (z-fighting). Offset by 0.01 or increase `camera.near`.
- Scene stretched after resize: update `camera.aspect`, call `camera.updateProjectionMatrix()`, then `renderer.setSize`.
- `InstancedMesh` not showing changes: set `mesh.instanceMatrix.needsUpdate = true` (and `instanceColor.needsUpdate`) after edits.
- Seeded randomness: `Math.random` changes every reload. Use a small seeded generator (mulberry32) so screenshots are comparable.

```js
function mulberry32(a) { return () => { a |= 0; a = a + 0x6D2B79F5 | 0; let t = Math.imul(a ^ a >>> 15, 1 | a); t = t + Math.imul(t ^ t >>> 7, 61 | t) ^ t; return ((t ^ t >>> 14) >>> 0) / 4294967296; }; }
const rand = mulberry32(42);
```
