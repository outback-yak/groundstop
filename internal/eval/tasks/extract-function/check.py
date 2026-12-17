import handlers
src = open("handlers.py").read()
if src.count("fullmatch") != 1: fail("the validation regex should appear exactly once")
if handlers.validate_email("  Bob@Example.COM ") != "bob@example.com": fail("validate_email does not clean the address")
for bad in ["", "   ", "nope", "a@b"]:
    try: handlers.validate_email(bad); fail("accepted " + repr(bad))
    except ValueError: pass
if handlers.signup(" A@B.io", "a") != {"action": "signup", "email": "a@b.io", "name": "a"}: fail("signup changed")
if handlers.invite("C@D.org ", "z") != {"action": "invite", "email": "c@d.org", "by": "z"}: fail("invite changed")
try: handlers.invite("bad", "z"); fail("invite accepts bad email")
except ValueError: pass
ok()
