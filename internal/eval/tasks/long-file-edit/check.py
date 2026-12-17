import difflib, importlib
orig = open(os.path.join(CHECK_DIR, "engine.py")).read().splitlines()
new = open("engine.py").read().splitlines()
changed = [l for l in difflib.unified_diff(orig, new, lineterm="", n=0) if l[:1] in "+-" and not l.startswith(("+++", "---"))]
if len(changed) > 8: fail(f"{len(changed)} lines changed; expected a handful")
engine = importlib.import_module("engine")
if engine.RETRY_LIMIT != 5: fail("RETRY_LIMIT is not 5")
if engine.compute_backoff(1) != 0.5 or engine.compute_backoff(4) != 4.0: fail("compute_backoff changed for small attempts")
if engine.compute_backoff(20) != 30.0: fail("compute_backoff(20) is not capped at 30")
if engine.helper_260(2) != 520 or engine.helper_001(3) != 3: fail("helpers changed")
ok()
