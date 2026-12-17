want = {"server": {"host": "0.0.0.0", "port": 8080, "debug": False}, "cache": {"enabled": True, "ttl_seconds": 300, "ratio": 0.75, "name": "main cache"}, "auth": {"secure": True, "provider": "local", "retries": 3}}
try: got = json.load(open("config.json"))
except Exception as e: fail("config.json missing or not JSON: " + str(e))
if got != want: fail("got " + json.dumps(got))
ok()
