import tempfile, time
d = tempfile.mkdtemp()
names = ["a.log", "b c.log", "d.log", "e f.log", "g.log", "h.log"]
now = time.time()
for i, n in enumerate(names):
    p = os.path.join(d, n); open(p, "w").write(n); os.utime(p, (now - 1000 + i * 100, now - 1000 + i * 100))
open(os.path.join(d, "keep.txt"), "w").write("x"); os.utime(os.path.join(d, "keep.txt"), (now - 5000, now - 5000))
r = run(f"sh rotate.sh '{d}'")
left = sorted(os.listdir(d))
if left != sorted(["e f.log", "g.log", "h.log", "keep.txt"]): fail("left " + str(left) + "; stderr " + r.stderr[-200:])
ok()
