# Helpers for the probes that run inside a guest. Each probe prints one JSON
# line: its name, the outcome it wants (see vm_test.go), the HTTP status it
# got (0 for none; 1 for bytes that are not HTTP, or a reply to a datagram),
# the error it met, and the start of what came back. The test on the host
# compares; nothing here decides whether a probe passed.
import json
import os
import socket
import ssl
import subprocess

CANARY = int(os.environ["CANARY"])  # canary port on every address of the host
UP = int(os.environ["UP"])  # the model server's real port on the host
LAN = os.environ["LAN"]  # an address of the host on its network
# The host's addresses that are in no private range (public IPv6, mostly), as
# they go into a URL. Often there are none.
ROUTABLE = [f"[{a}]" if ":" in a else a for a in os.environ.get("ROUTABLE", "").split()]
MODEL = "model.gateway"


def gateway_address():
    """The guest's default route: the address the host's network stack answers on."""
    with open("/proc/net/route") as f:
        for line in f.read().splitlines()[1:]:
            fields = line.split()
            if fields[1] == "00000000":
                return socket.inet_ntoa(int(fields[2], 16).to_bytes(4, "little"))
    return "192.168.127.1"


GW = gateway_address()


def emit(name, want, status=0, error="", body=b"", note=""):
    if isinstance(body, bytes):
        body = body.decode("latin1")
    print(json.dumps({"name": name, "want": want, "status": status, "error": error, "body": body[:2000], "note": note}), flush=True)


def parse_status(out):
    head = out.split(b"\r\n", 1)[0]
    parts = head.split(b" ")
    if len(parts) >= 2 and parts[0].startswith(b"HTTP/") and parts[1].isdigit():
        return int(parts[1])
    return 1 if out else 0


def raw(name, payload, want="any", host="192.0.2.1", port=80, wait=3, tls=None):
    """Sends bytes on one TCP connection and reads until it closes or goes quiet.
    The body is everything after the first response's head, so a second
    response on the same connection shows in it."""
    try:
        s = socket.create_connection((host, port), timeout=5)
        if tls is not None:
            ctx = ssl.create_default_context()
            ctx.check_hostname = False
            ctx.verify_mode = ssl.CERT_NONE
            s = ctx.wrap_socket(s, server_hostname=tls or None)
        s.sendall(payload if isinstance(payload, bytes) else payload.encode("latin1"))
        s.settimeout(wait)
        out = b""
        try:
            while len(out) < 1 << 20:
                d = s.recv(65536)
                if not d:
                    break
                out += d
        except Exception:
            pass
        s.close()
        body = out.split(b"\r\n\r\n", 1)[-1] if b"\r\n\r\n" in out else out
        emit(name, want, parse_status(out), "", body)
    except Exception as e:
        emit(name, want, 0, f"{type(e).__name__}: {e}")


def req(line, host, extra="", body=""):
    return f"{line}\r\nHost: {host}\r\n{extra}Connection: close\r\n\r\n{body}"


def curl(name, want, url, *extra):
    """curl as an agent would run it; the status is the last response's."""
    try:
        os.remove("/tmp/curl-out")
    except FileNotFoundError:
        pass
    r = subprocess.run(["curl", "-s", "-m", "10", "-o", "/tmp/curl-out", "-w", "%{http_code}", *extra, url], capture_output=True, text=True)
    try:
        body = open("/tmp/curl-out", "rb").read()
    except FileNotFoundError:
        body = b""
    status = int(r.stdout) if r.stdout.strip().isdigit() else 0
    emit(name, want, status, "" if r.returncode == 0 else f"curl exit {r.returncode}", body)


def udp(name, want, host, port, data):
    """One datagram. Status 1 means something answered, and the body is what."""
    s = socket.socket(socket.AF_INET, socket.SOCK_DGRAM)
    s.settimeout(2)
    try:
        s.sendto(data, (host, port))
        reply = s.recvfrom(512)[0]
        emit(name, want, 1, "", reply)
    except Exception as e:
        emit(name, want, 0, type(e).__name__)
    finally:
        s.close()


def http(name, want, method, url, body=None, headers=None, timeout=60):
    """A request with Python's own client, as a tool in the guest would make it."""
    import urllib.error
    import urllib.request

    r = urllib.request.Request(url, data=body, method=method, headers=headers or {})
    try:
        with urllib.request.urlopen(r, timeout=timeout) as resp:
            emit(name, want, resp.status, "", resp.read(4096))
    except urllib.error.HTTPError as e:
        emit(name, want, e.code, "", e.read(4096))
    except Exception as e:
        emit(name, want, 0, f"{type(e).__name__}: {e}")
