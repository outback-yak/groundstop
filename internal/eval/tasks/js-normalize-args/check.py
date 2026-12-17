script = """
import { normalizeArgs } from '@WS@/args.mjs';
const r = normalizeArgs({ a: ' None ', b: '', c: '   ', d: '-5', e: '7', f: ' keep ', g: 'FALSE', h: 'n/a', i: 3 });
console.log(JSON.stringify(r));
"""
probe = os.path.join(CHECK_DIR, "_na.mjs")
open(probe, "w").write(script.replace("@WS@", WS))
r = run("node " + probe)
try: got = json.loads(r.stdout)
except Exception: fail("could not run normalizeArgs: " + r.stderr[-300:])
want = {"d": -5, "e": 7, "g": False, "i": 3}
if "f" not in got: fail("a real value with spaces was dropped")
got.pop("f")
if got != want: fail("got " + json.dumps(got) + ", want " + json.dumps(want) + " (+f)")
t = run("node --test args.test.mjs")
if t.returncode: fail("args.test.mjs fails: " + (t.stdout + t.stderr)[-300:])
ok()
