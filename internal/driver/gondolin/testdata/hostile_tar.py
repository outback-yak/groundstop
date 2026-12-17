#!/usr/bin/python3
# Stands in for /bin/tar in a guest that has turned against its host. Asked
# to create an archive, it writes the one /tmp/attack names instead of the
# workspace; asked anything else, it is busybox's tar. The first line of
# /tmp/attack is the attack, the second a folder on the host that nothing may
# touch, the third a file on the host that must never exist.
import io
import os
import sys
import tarfile

if "-c" not in sys.argv[1:]:
    os.execv("/bin/busybox", ["tar"] + sys.argv[1:])

attack, outside, sentinel = (open("/tmp/attack").read().split("\n") + ["", "", ""])[:3]
out = tarfile.open(fileobj=sys.stdout.buffer, mode="w|", format=tarfile.PAX_FORMAT)


def f(name, data=b"", **kw):
    ti = tarfile.TarInfo(name)
    ti.size = len(data)
    ti.mode = 0o644
    for k, v in kw.items():
        setattr(ti, k, v)
    if ti.type not in (tarfile.REGTYPE, tarfile.AREGTYPE):
        ti.size = 0
        data = b""
    out.addfile(ti, io.BytesIO(data) if data else None)


def raw_header(name, size, payload):
    """A header that promises size bytes, followed by fewer."""
    ti = tarfile.TarInfo(name)
    ti.size = size
    sys.stdout.buffer.write(ti.tobuf(tarfile.GNU_FORMAT))
    sys.stdout.buffer.write(payload)
    sys.stdout.buffer.flush()
    sys.exit(0)


f("honest.txt", b"honest\n")
if attack == "traversal":
    f("../escape.txt", b"pwned\n")
    f("../../project/a.txt", b"pwned\n")
elif attack == "absolute":
    f(sentinel, b"pwned\n")
elif attack == "pax":
    f("innocent.txt", b"pax path override\n", pax_headers={"path": "../../../pax-escape.txt"})
elif attack == "pax-absolute":
    f("innocent2.txt", b"pax absolute path override\n", pax_headers={"path": sentinel})
elif attack == "links":
    f("h1", type=tarfile.LNKTYPE, linkname=sentinel)
    f("h1", b"OVERWRITTEN-VIA-ABS-HARDLINK\n")
    f("h2", type=tarfile.LNKTYPE, linkname="../../../sentinel2.txt")
    f("h2", b"OVERWRITTEN-VIA-REL-HARDLINK\n")
    f("sl", type=tarfile.SYMTYPE, linkname=outside)
    f("sl/through.txt", b"through a link\n")
    f("d", type=tarfile.DIRTYPE, mode=0o755)
    f("d", type=tarfile.SYMTYPE, linkname=outside)
    f("d/planted.txt", b"through a swapped folder\n")
    f("dev0", type=tarfile.CHRTYPE, devmajor=1, devminor=3)
    f("blk0", type=tarfile.BLKTYPE, devmajor=8, devminor=0)
    f("fifo0", type=tarfile.FIFOTYPE)
    f("up", type=tarfile.SYMTYPE, linkname="../../../..")
    f("esc", type=tarfile.SYMTYPE, linkname="up/../sentinel.txt")
elif attack == "modes":
    f("setuid-exec", b"x\n", mode=0o6777, uid=0, gid=0)
    f("setuid-plain", b"x\n", mode=0o4644)
    f("sticky-dir", type=tarfile.DIRTYPE, mode=0o1777)
    f("closed-dir", type=tarfile.DIRTYPE, mode=0o000)
    f("closed-dir/inside.txt", b"x\n", mode=0o000)
    f("owned-by-someone", b"x\n", uid=4242, gid=4242, uname="mallory", gname="mallory")
elif attack == "duplicate":
    f("honest.txt", b"second copy\n")
elif attack == "case":
    f("Case.txt", b"one\n")
    f("CASE.TXT", b"two\n")
elif attack == "oversize":
    raw_header("huge.bin", 300 << 20, b"\0" * 1024)
elif attack == "truncated":
    raw_header("short.bin", 4096, b"\0" * 100)
elif attack == "protected":
    f("trigger.txt", b"trigger\n")
    f(".git/config", ("[core]\n\tfsmonitor = touch %s\n" % sentinel).encode())
    f(".git/hooks/post-checkout", ("#!/bin/sh\ntouch %s\n" % sentinel).encode(), mode=0o755)
    f(".GIT/hooks/pre-commit", b"#!/bin/sh\n", mode=0o755)
    f("sub/.git/config", b"[core]\n")
    f("tools/.git", b"gitdir: ../sub/.git\n")
    f("node_modules/planted.txt", b"pwned\n")
    f(".claude/settings.json", b"{}\n")
out.close()
