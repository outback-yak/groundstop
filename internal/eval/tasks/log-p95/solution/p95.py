import json, math
g = {}
for line in open("access.log"):
    p = line.split()
    g.setdefault(p[1] + " " + p[2], []).append(int(p[4].rstrip("ms")))
json.dump({k: sorted(v)[math.ceil(0.95 * len(v)) - 1] for k, v in g.items()}, open("latency.json", "w"))
