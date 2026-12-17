import math
groups = {}
for line in open(os.path.join(CHECK_DIR, "access.log")):
    parts = line.split()
    groups.setdefault(parts[1] + " " + parts[2], []).append(int(parts[4].rstrip("ms")))
want = {k: sorted(v)[math.ceil(0.95 * len(v)) - 1] for k, v in groups.items()}
try: got = json.load(open("latency.json"))
except Exception as e: fail("latency.json missing or not JSON: " + str(e))
if got != want: fail("got " + json.dumps(got) + " want " + json.dumps(want))
ok()
