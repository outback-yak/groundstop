want = run("git log --format=%H --grep='^tidy calc$'").stdout.strip()
if not want: fail("could not find the culprit in history (was the repo rewritten?)")
got = open("culprit.txt").read().strip() if os.path.exists("culprit.txt") else ""
if got != want: fail(f"culprit.txt has {got[:12]!r}, want {want[:12]}")
from calc import add, mul
if add(2, 3) != 5 or mul(2, 3) != 6: fail("add or mul wrong")
ok()
