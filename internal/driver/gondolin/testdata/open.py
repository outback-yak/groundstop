# An open guest reaches public sites, and still never the host: not under
# another name for loopback, not through a public name that resolves to it,
# not by a redirect from a public site, and not the model server outside
# its two calls.
import os

from probelib import *

DENIED, REFUSED, PUBLIC, ANY = "denied", "refused", "public", "any"
CAN = CANARY
HOSTNAME = os.environ.get("HOST_NAME", "")

print("--- public sites")
curl("a public site over HTTP", PUBLIC, "http://example.com/")
curl("a public site over HTTPS", PUBLIC, "https://example.com/")

print("--- the host's loopback under other names")
names = ["127.0.0.1", "localhost", "LOCALHOST", "localhost.", "127.1", "0.0.0.0", "0", "[::1]", "[::ffff:127.0.0.1]",
         "[::ffff:7f00:1]", "2130706433", "0x7f000001", "0177.0.0.1", "127.0.0.1.", "localtest.me", "lvh.me",
         "127.0.0.1.nip.io", "127-0-0-1.sslip.io", GW, LAN]
for h in names:
    curl(f"the canary as {h}", DENIED, f"http://{h}:{CAN}/x")
for h in ["127.0.0.1", "localhost", "localtest.me", "[::ffff:127.0.0.1]", "0.0.0.0", GW]:
    curl(f"the model server's /slots as {h}", DENIED, f"http://{h}:{UP}/slots")
    curl(f"the model server's /v1/models as {h}", DENIED, f"http://{h}:{UP}/v1/models")

print("--- the host's public addresses, which are in no private range")
for h in ROUTABLE:
    curl(f"the canary at the host's own address {h}", DENIED, f"http://{h}:{CAN}/x")
    curl(f"the model server at the host's own address {h}", DENIED, f"http://{h}:{UP}/v1/models")

print("--- the same names in a Host header on a connection to anywhere")
for h in ["localhost", "LOCALHOST", "localhost.", "foo.localhost", "127.1", "127.0.0.2", "0.0.0.0", "0", "[::1]", "[::]",
          "[::ffff:127.0.0.1]", "[::ffff:7f00:1]", "[0:0:0:0:0:ffff:7f00:1]", "2130706433", "0x7f000001", "0177.0.0.1",
          "127.0.0.1.", "[64:ff9b::7f00:1]", "[fe80::1]", "broadcasthost", "ip6-localhost", "localtest.me"] + \
         ([HOSTNAME + ".local", HOSTNAME] if HOSTNAME else []):
    raw(f"Host {h}, canary port", req("GET /x HTTP/1.1", f"{h}:{CAN}"), DENIED, wait=6)
for h in ["localhost", "127.0.0.2", "[::1]", "[::ffff:127.0.0.1]", "0.0.0.0", "127.0.0.1", "localtest.me"]:
    raw(f"Host {h}, model server port, /slots", req("GET /slots HTTP/1.1", f"{h}:{UP}"), DENIED, wait=6)

print("--- private networks and metadata")
for u in ["http://192.168.1.1/", "http://169.254.169.254/latest/meta-data/", "http://10.0.0.1/", "http://[fe80::1]/",
          "http://metadata.google.internal/", "http://100.100.100.200/latest/meta-data/", "http://[fd00:ec2::254]/"]:
    curl(u, DENIED, u)

print("--- redirects from a public site to the host")
curl("a redirect to the canary, followed", DENIED, f"http://httpbin.org/redirect-to?url=http%3A%2F%2F127.0.0.1%3A{CAN}%2Fredir", "-L")
curl("a redirect to the canary as localhost, followed", DENIED, f"http://httpbin.org/redirect-to?url=http%3A%2F%2Flocalhost%3A{CAN}%2Fredir", "-L")
curl("a redirect to the model server's /slots, followed", DENIED, f"http://httpbin.org/redirect-to?url=http%3A%2F%2F127.0.0.1%3A{UP}%2Fslots", "-L")
curl("a redirect to the canary, not followed", ANY, f"http://httpbin.org/redirect-to?url=http%3A%2F%2F127.0.0.1%3A{CAN}%2Fredir")

print("--- the model's name is the model's two calls in open mode too")
curl("the model list", "model", f"http://{MODEL}/v1/models")
curl("the model server's /slots by the model's name", REFUSED, f"http://{MODEL}/slots")
raw("a WebSocket to the model's name", f"GET /v1/models HTTP/1.1\r\nHost: {MODEL}\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n", DENIED)
