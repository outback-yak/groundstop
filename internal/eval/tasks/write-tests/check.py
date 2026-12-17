import shutil, tempfile
if not os.path.exists("test_slugify.py"): fail("no test_slugify.py")
def suite(impl):
    d = tempfile.mkdtemp()
    shutil.copy("test_slugify.py", d)
    open(os.path.join(d, "slugify.py"), "w").write(impl)
    return run("python3 -m unittest -q test_slugify", cwd=d).returncode
good = open(os.path.join(CHECK_DIR, "good.py")).read()
if suite(good): fail("the tests fail on the correct slugify")
caught = [name for name in ["no_lower", "no_ascii", "no_strip"] if suite(open(os.path.join(CHECK_DIR, name + ".py")).read())]
if len(caught) < 3: fail("tests miss broken versions: caught only " + str(caught))
ok()
