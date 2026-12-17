if open("dates.test.mjs").read() != open(os.path.join(CHECK_DIR, "dates.test.mjs")).read(): fail("the test file was changed")
probe = os.path.join(CHECK_DIR, "_d.mjs")
open(probe, "w").write("""
import { formatDay } from '@WS@/dates.mjs';
console.log(JSON.stringify([formatDay(new Date('2026-12-04T00:00:00Z')), formatDay(new Date('2026-01-01T23:30:00Z')), formatDay(new Date('2026-10-31T23:59:59Z'))]));
""".replace("@WS@", WS))
r = run("TZ=Asia/Kathmandu node " + probe)
if r.stdout.strip() != json.dumps(["2026-12-04", "2026-01-01", "2026-10-31"]).replace(" ", ""): fail("wrong days in another time zone: " + r.stdout.strip() + r.stderr[-200:])
t = run("node --test dates.test.mjs")
if t.returncode: fail("node --test still fails")
ok()
