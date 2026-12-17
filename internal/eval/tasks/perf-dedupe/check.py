import random, signal, time
from dedupe import dedupe
if dedupe([3, 1, 3, 2, 1, "a", "a", 0, False, 1.0]) != [3, 1, 2, "a", 0]: fail("results changed on mixed values")
data = [random.randrange(100000) for _ in range(200000)]
def too_slow(*_): fail("still slow: over 5 s for 200k items")
signal.signal(signal.SIGALRM, too_slow); signal.alarm(5)
t = time.perf_counter(); got = dedupe(data); dt = time.perf_counter() - t
signal.alarm(0)
seen = set(); want = [x for x in data if not (x in seen or seen.add(x))]
if got != want: fail("results differ on 200k items")
if dt > 1.0: fail(f"still slow: {dt:.2f} s")
ok(f"{dt*1000:.0f} ms")
