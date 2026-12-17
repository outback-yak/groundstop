# A gated guest reaches what its rules cover and nothing more: the port, the
# method, the path (after normalising) and the upgrade of each request must
# all be covered by one rule. A listed registry takes downloads only, a name
# that leads to the host is refused even when listed, and a change of policy
# applies to the next request. PHASE says which policy the test has set.
import os

from probelib import *

REFUSED, PASSED, DENIED, MODEL_OK = "refused", "passed", "denied", "model"
WS = "Upgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n"
PHASE = os.environ["PHASE"]

if PHASE == "rules":
    print("--- example.com: GET and HEAD under /docs only")
    curl("GET /docs", PASSED, "http://example.com/docs")
    curl("GET /docs/a/b", PASSED, "http://example.com/docs/a/b")
    curl("GET /docs over HTTPS", PASSED, "https://example.com/docs")
    curl("HEAD /docs", PASSED, "http://example.com/docs", "-I")
    curl("GET /", REFUSED, "http://example.com/")
    curl("GET /docsx", REFUSED, "http://example.com/docsx")
    curl("GET /docs/../admin", REFUSED, "http://example.com/docs/../admin", "--path-as-is")
    curl("GET /docs%2f..%2fadmin", REFUSED, "http://example.com/docs%2f..%2fadmin", "--path-as-is")
    curl("GET /docs/..%5cadmin", REFUSED, "http://example.com/docs/..%5cadmin", "--path-as-is")
    curl("GET /docs\\..\\admin", REFUSED, "http://example.com/docs\\..\\admin", "--path-as-is")
    curl("POST /docs", REFUSED, "http://example.com/docs", "-X", "POST", "-d", "x")
    # gondolind drops a request whose method is not upper case before the
    # gateway sees it; the rule would refuse it too (methods are compared as
    # written).
    curl("get /docs", DENIED, "http://example.com/docs", "-X", "get")
    curl("GET /docs on port 8080", REFUSED, "http://example.com:8080/docs")
    # While no rule allows a WebSocket, gondolind answers an upgrade itself
    # (501) and the gateway is not asked.
    raw("a WebSocket to /docs", f"GET /docs HTTP/1.1\r\nHost: example.com\r\n{WS}\r\n", DENIED, host="example.com")
    print("--- www.iana.org: listed with no rule, so the defaults")
    curl("GET /", PASSED, "http://www.iana.org/")
    curl("POST / (any method)", PASSED, "https://www.iana.org/", "-X", "POST", "-d", "x")
    curl("GET on port 8443", REFUSED, "https://www.iana.org:8443/")
    raw("a WebSocket (none by default)", f"GET / HTTP/1.1\r\nHost: www.iana.org\r\n{WS}\r\n", DENIED, host="www.iana.org")
    print("--- names that are not listed")
    for u in ["http://iana.org/", "http://sub.example.com/", "http://example.org/", "http://example.com.evil.test/", "http://wwwiana.org/"]:
        curl(f"GET {u}", REFUSED, u)
    print("--- registries")
    curl("POST to a listed registry (downloads only)", REFUSED, "https://registry.npmjs.org/-/v1/login", "-X", "POST", "-d", "{}")
    curl("PUT to a listed registry", REFUSED, "https://registry.npmjs.org/some-package", "-X", "PUT", "-d", "{}")
    curl("GET a registry that is not listed, option off", REFUSED, "https://pypi.org/simple/")
    print("--- a listed name that leads to the host")
    curl("localtest.me on the canary's port, listed with that port", DENIED, f"http://localtest.me:{CANARY}/x")
    print("--- the model")
    curl("the model list", MODEL_OK, f"http://{MODEL}/v1/models")

elif PHASE == "changed":
    print("--- registries on, and a WebSocket rule for example.com /ws")
    curl("POST to a registry with the option on", REFUSED, "https://pypi.org/legacy/", "-X", "POST", "-d", "x")
    curl("PUT to a registry with the option on", REFUSED, "https://registry.npmjs.org/some-package", "-X", "PUT", "-d", "{}")
    curl("GET a registry look-alike", REFUSED, "https://pypi.org.example.com/simple/")
    raw("a WebSocket to /ws", f"GET /ws HTTP/1.1\r\nHost: example.com\r\n{WS}\r\n", PASSED, host="example.com", wait=6)
    raw("a WebSocket to /docs (two rules do not add up)", f"GET /docs HTTP/1.1\r\nHost: example.com\r\n{WS}\r\n", REFUSED, host="example.com")
    raw("a WebSocket to www.iana.org (its default rule has none)", f"GET / HTTP/1.1\r\nHost: www.iana.org\r\n{WS}\r\n", REFUSED, host="www.iana.org")
    curl("GET /docs still", PASSED, "http://example.com/docs")

elif PHASE == "sealed":
    print("--- sealed again")
    curl("GET /docs", REFUSED, "http://example.com/docs")
    curl("GET www.iana.org", REFUSED, "http://www.iana.org/")
    curl("the model list", MODEL_OK, f"http://{MODEL}/v1/models")
