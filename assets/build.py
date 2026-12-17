#!/usr/bin/env python3
"""Regenerate every Groundstop brand asset in this directory.

    python3 assets/build.py

Needs `rsvg-convert` (librsvg) and the Hanken Grotesk font (SIL Open Font License) installed.
The font is only needed here: every SVG this writes carries its lettering as outlines, so the
results render the same on a machine without it.

The mark is two shapes: a dot, the agent, held just above a line, the ground it does not leave.
Everything below is derived from the numbers in this file.
"""
import re
import struct
import subprocess
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
PNG = HERE / "png"

ASPHALT = "#100F0E"  # the tile
YELLOW = "#FFCC00"  # the dot
BONE = "#ECE8DF"  # the line, and lettering on dark
INK = "#181613"  # lettering on light
DUST = "#B3AD9F"  # secondary lettering on dark

FONT = "Hanken Grotesk"
CAP = 0.70  # cap height of the font, in em

# ---- the mark, on a 64 unit tile -------------------------------------------------------------
TILE = 64
RADIUS = 15
DOT_R = 14
DOT_Y = 26.5  # centre of the dot; it is centred left to right
LINE_X, LINE_W = 9, 46
LINE_Y, LINE_H = 43.5, 6.5
MARK_TOP, MARK_BOTTOM = DOT_Y - DOT_R, LINE_Y + LINE_H


def n(v):
    """A number as short text."""
    return f"{v:.2f}".rstrip("0").rstrip(".")


def shapes(dot=YELLOW, line=BONE):
    """The dot and the line, without a tile."""
    return (
        f'<circle cx="{n(TILE / 2)}" cy="{n(DOT_Y)}" r="{n(DOT_R)}" fill="{dot}"/>'
        f'<rect x="{n(LINE_X)}" y="{n(LINE_Y)}" width="{n(LINE_W)}" height="{n(LINE_H)}" fill="{line}"/>'
    )


def tile(ground=ASPHALT, dot=YELLOW, line=BONE, radius=RADIUS):
    """The mark: the dot and the line on a rounded tile."""
    return f'<rect width="{TILE}" height="{TILE}" rx="{radius}" fill="{ground}"/>' + shapes(dot, line)


def svg(width, height, body, view=None, title="Groundstop"):
    view = view or f"0 0 {n(width)} {n(height)}"
    return (
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{n(width)}" height="{n(height)}" viewBox="{view}" '
        f'role="img" aria-label="{title}"><title>{title}</title>{body}</svg>\n'
    )


# ---- lettering as outlines -------------------------------------------------------------------
NUM = re.compile(r"-?\d+\.?\d*")


def outline(text, size, x=0.0, baseline=0.0, weight=800, spacing=0.0):
    """Set `text` with its left edge at x and return (path data, right edge)."""
    pad = size * 2
    w, h = int(len(text) * size + pad * 2), int(size * 4)
    src = (
        f'<svg xmlns="http://www.w3.org/2000/svg" width="{w}" height="{h}">'
        f'<text x="{pad}" y="{pad}" font-family="{FONT}" font-weight="{weight}" font-size="{size}" '
        f'letter-spacing="{spacing}">{text}</text></svg>'
    )
    with tempfile.NamedTemporaryFile("w", suffix=".svg", delete=False) as f:
        f.write(src)
    out = subprocess.run(["rsvg-convert", "-f", "svg", f.name], check=True, capture_output=True, text=True).stdout
    Path(f.name).unlink()
    paths = re.findall(r'\bd="([^"]+)"', out)
    if not paths:
        raise SystemExit(f"rsvg-convert drew no outlines for {text!r}: is {FONT} installed?")
    tokens = re.findall(r"[A-Za-z]|-?\d+\.?\d*", " ".join(paths))
    # Every command cairo writes (M, L, C, Z) is absolute, so coordinates simply alternate x, y.
    xs = [float(t) for i, t in enumerate(t for t in tokens if NUM.fullmatch(t)) if i % 2 == 0]
    left = min(xs)
    dx, dy = x - left, baseline - pad
    moved, is_x = [], True
    for t in tokens:
        if NUM.fullmatch(t):
            moved.append(n(float(t) + (dx if is_x else dy)))
            is_x = not is_x
        else:
            moved.append(t)
            is_x = True
    return " ".join(moved), max(xs) + dx


# ---- files -----------------------------------------------------------------------------------
def write(name, text):
    (HERE / name).write_text(text)
    print("wrote", name)


def png(src, name, width=None, height=None):
    PNG.mkdir(exist_ok=True)
    cmd = ["rsvg-convert", str(HERE / src), "-o", str(PNG / name)]
    if width:
        cmd += ["-w", str(width)]
    if height:
        cmd += ["-h", str(height)]
    subprocess.run(cmd, check=True)
    print("wrote", f"png/{name}")


def ico(name, sizes):
    """An .ico holding the favicon PNGs as they are."""
    blobs = [(s, (PNG / f"favicon-{s}.png").read_bytes()) for s in sizes]
    head = struct.pack("<HHH", 0, 1, len(blobs))
    offset = 6 + 16 * len(blobs)
    entries = b""
    for s, blob in blobs:
        entries += struct.pack("<BBBBHHII", s % 256, s % 256, 0, 0, 1, 32, len(blob), offset)
        offset += len(blob)
    (HERE / name).write_bytes(head + entries + b"".join(b for _, b in blobs))
    print("wrote", name)


def main():
    # The mark, its inverse, and a one-colour version that takes the colour of the text around it.
    write("mark.svg", svg(TILE, TILE, tile()))
    write("mark-inverse.svg", svg(TILE, TILE, tile(ground=YELLOW, dot=ASPHALT, line=ASPHALT)))
    write(
        "mark-mono.svg",
        svg(
            TILE,
            TILE,
            f'<mask id="cut"><rect width="{TILE}" height="{TILE}" rx="{RADIUS}" fill="#fff"/>'
            f'{shapes("#000", "#000")}</mask>'
            f'<rect width="{TILE}" height="{TILE}" fill="currentColor" mask="url(#cut)"/>',
        ),
    )

    # The wordmark: capitals as tall as the mark, top of the dot to the underside of the line.
    cap = MARK_BOTTOM - MARK_TOP
    size = cap / CAP
    track = size * 0.03
    for ground, colour in (("dark", BONE), ("light", INK)):
        d, right = outline("GROUNDSTOP", size, 0, MARK_BOTTOM, spacing=track)
        write(
            f"wordmark-on-{ground}.svg",
            svg(right, cap, f'<path fill="{colour}" d="{d}"/>', view=f"0 {n(MARK_TOP)} {n(right)} {n(cap)}"),
        )
        # On dark ground the tile would vanish into the page, so the two shapes stand alone there.
        mark, start = (shapes(), TILE - LINE_X + 16) if ground == "dark" else (tile(), TILE + 20)
        d, right = outline("GROUNDSTOP", size, start, MARK_BOTTOM, spacing=track)
        view = f"{LINE_X} 0 {n(right - LINE_X)} {TILE}" if ground == "dark" else None
        width = right - LINE_X if ground == "dark" else right
        write(f"lockup-on-{ground}.svg", svg(width, TILE, mark + f'<path fill="{colour}" d="{d}"/>', view=view))

    # Favicon: the same two shapes redrawn on a 32 unit grid so the line lands on whole pixels.
    write(
        "favicon.svg",
        svg(32, 32, f'<rect width="32" height="32" rx="7" fill="{ASPHALT}"/><circle cx="16" cy="13" r="7" fill="{YELLOW}"/>'
            f'<rect x="4" y="22" width="24" height="4" fill="{BONE}"/>'),
    )
    # Square, for places that round the corners themselves (iOS, Android).
    write("icon-square.svg", svg(TILE, TILE, tile(radius=0)))

    # Social card, 1280 by 640: the headline, and the mark again at the scale of the page.
    W, H, M = 1280, 640, 80
    s = 56 / TILE
    lock, _ = outline("GROUNDSTOP", size, TILE - LINE_X + 16, MARK_BOTTOM, spacing=track)
    head, head_right = outline("Agents hold short.", 118, M, 330, spacing=-2.6)
    line1, _ = outline("A coding agent runs in a virtual machine on your own computer.", 30, M, 392, weight=500)
    line2, _ = outline("Nothing leaves without clearance.", 30, M, 432, weight=500)
    ground_y, dot_r = 548, 46
    write(
        "social-card.svg",
        svg(
            W,
            H,
            f'<rect width="{W}" height="{H}" fill="{ASPHALT}"/>'
            f'<g transform="translate({n(M - LINE_X * s)} 64) scale({n(s)})">{shapes()}<path fill="{BONE}" d="{lock}"/></g>'
            f'<path fill="{BONE}" d="{head}"/><path fill="{DUST}" d="{line1} {line2}"/>'
            f'<circle cx="{W - M - dot_r}" cy="{ground_y - 12 - dot_r}" r="{dot_r}" fill="{YELLOW}"/>'
            f'<rect x="0" y="{ground_y}" width="{W}" height="18" fill="{BONE}"/>',
            title="Groundstop: agents hold short",
        ),
    )
    assert head_right < W - M, "headline runs past the right margin"

    for size_px in (64, 128, 256, 512, 1024):
        png("mark.svg", f"mark-{size_px}.png", width=size_px)
    png("mark-inverse.svg", "mark-inverse-512.png", width=512)
    for size_px in (16, 32, 48):
        png("favicon.svg", f"favicon-{size_px}.png", width=size_px)
    png("icon-square.svg", "apple-touch-icon.png", width=180)
    png("icon-square.svg", "icon-192.png", width=192)
    png("icon-square.svg", "icon-512.png", width=512)
    png("lockup-on-dark.svg", "lockup-on-dark.png", height=256)
    png("lockup-on-light.svg", "lockup-on-light.png", height=256)
    png("social-card.svg", "social-card.png", width=W)
    ico("favicon.ico", (16, 32, 48))


if __name__ == "__main__":
    main()
