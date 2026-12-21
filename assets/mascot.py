#!/usr/bin/env python3
"""Draws Groundstop's yak: assets/mascot.svg, and the copy of it in the Mac app
(macos/Sources/Groundstop/UI/Mascot.swift).

    python3 assets/mascot.py

The yak is minimal on purpose: one flat colour for each part (horns, ears,
head, fringe, muzzle, eyes, cap), no gradients, no strokes but the smile and
the cap's gold line, so that it reads at the 28 points of the sidebar as well
as at 150 on the Overview. Its shaggy hair is the round locks of its outline
and its fringe; its cap is a captain's cap with the sun over the ground line on
its badge. The app draws it with NSImage, which knows paths and fills, and no
filters.
"""

import pathlib
import re

ROOT = pathlib.Path(__file__).resolve().parent.parent

# ---- the palette: flat colours, one per part --------------------------

FUR = "#5E3A25"      # the head
FRINGE = "#80522F"   # the fringe under the cap
EAR = "#47291A"
HORN = "#E0CFAE"
MUZZLE = "#EFE3CD"
INK = "#1B120C"      # eyes and nostrils
SMILE = "#8A6E58"
CAP = "#F8F4EB"
CAP_SHADE = "#E2D9C7"  # the crown's side, under its top
BAND = "#1D2846"
VISOR = "#121214"
GOLD = "#E7B93C"
SUN = "#FFCC00"
GROUND = "#ECE8DF"


def mirrored(d):
    """A path drawn for the left side, and the same on the right (x = 256)."""
    return [d, d.replace("<path ", '<path transform="matrix(-1 0 0 1 512 0)" ', 1)]


def svg():
    parts = [
        '<svg xmlns="http://www.w3.org/2000/svg" width="512" height="512" viewBox="0 0 512 512" '
        'role="img" aria-label="Groundstop\'s yak, in a pilot\'s cap">',
        "  <title>Groundstop's yak</title>",
        "  <!-- horns: out from under the cap, then up, round at the tip -->",
        *mirrored(f'  <path d="M176 238C118 240 84 210 86 150C87 132 94 119 103 113C110 110 115 115 113 122'
                  f'C106 148 114 188 172 206Z" fill="{HORN}"/>'),
        "  <!-- ears -->",
        *mirrored(f'  <path d="M152 266C122 254 94 258 76 276C71 281 72 286 77 290C98 304 128 302 154 290Z" fill="{EAR}"/>'),
        "  <!-- the head, its shaggy hair ending in round locks -->",
        f'  <path d="M140 300C136 230 190 196 256 196C322 196 376 230 372 300C370 350 366 392 352 424'
        f'Q340 452 316 438Q300 466 278 448Q256 474 234 448Q212 466 196 438Q172 452 160 424'
        f'C146 392 142 350 140 300Z" fill="{FUR}"/>',
        "  <!-- the fringe -->",
        f'  <path d="M164 244L348 244L350 262Q344 294 318 280Q300 302 278 284Q256 306 234 284'
        f'Q212 302 194 280Q168 294 162 262Z" fill="{FRINGE}"/>',
        "  <!-- eyes -->",
        f'  <circle cx="204" cy="316" r="12.5" fill="{INK}"/>',
        f'  <circle cx="308" cy="316" r="12.5" fill="{INK}"/>',
        '  <circle cx="199.5" cy="311.5" r="4.2" fill="#FFFFFF"/>',
        '  <circle cx="303.5" cy="311.5" r="4.2" fill="#FFFFFF"/>',
        "  <!-- muzzle -->",
        f'  <path d="M194 374C194 338 224 328 256 328C288 328 318 338 318 374C318 408 292 424 256 424'
        f'C220 424 194 408 194 374Z" fill="{MUZZLE}"/>',
        f'  <ellipse cx="236" cy="364" rx="6.5" ry="9" transform="rotate(-14 236 364)" fill="{INK}"/>',
        f'  <ellipse cx="276" cy="364" rx="6.5" ry="9" transform="rotate(14 276 364)" fill="{INK}"/>',
        f'  <path d="M240 396Q256 406 272 396" fill="none" stroke="{SMILE}" stroke-width="4.5" stroke-linecap="round"/>',
        "  <!-- the cap, a little to one side -->",
        '  <g transform="rotate(-5 256 200)">',
        f'    <path d="M148 160C148 124 200 108 256 108C312 108 364 124 364 160C364 178 350 190 338 206'
        f'L174 206C162 190 148 178 148 160Z" fill="{CAP}"/>',
        f'    <path d="M152 170C192 190 320 190 360 170C356 182 348 192 338 206L174 206C164 192 156 182 152 170Z" fill="{CAP_SHADE}"/>',
        f'    <path d="M172 202L340 202L342 230C300 238 212 238 170 230Z" fill="{BAND}"/>',
        f'    <path d="M176 220C214 227 298 227 336 220" fill="none" stroke="{GOLD}" stroke-width="3.5" stroke-linecap="round"/>',
        f'    <path d="M166 228C212 240 300 240 346 228C356 240 352 254 336 258C296 268 216 268 176 258'
        f'C160 254 156 240 166 228Z" fill="{VISOR}"/>',
        "    <!-- the badge: wings, and the sun over the ground line -->",
        *["  " + w for w in mirrored(f'  <path d="M238 158C222 146 200 143 184 150C196 164 220 171 238 168Z" fill="{GOLD}"/>')],
        f'    <circle cx="256" cy="160" r="17" fill="{BAND}"/>',
        f'    <circle cx="256" cy="156" r="7" fill="{SUN}"/>',
        f'    <rect x="245" y="165" width="22" height="3.5" rx="1" fill="{GROUND}"/>',
        "  </g>",
        "</svg>",
    ]
    return "\n".join(parts) + "\n"


def main():
    text = svg()
    (ROOT / "assets" / "mascot.svg").write_text(text)
    swift = ROOT / "macos" / "Sources" / "Groundstop" / "UI" / "Mascot.swift"
    if swift.exists():
        src = swift.read_text()
        new, n = re.subn(r'(static let svg = """\n).*?(\n""")', lambda m: m.group(1) + text.rstrip("\n") + m.group(2), src, flags=re.S)
        if n != 1:
            raise SystemExit("Mascot.swift: the svg literal was not found")
        swift.write_text(new)
    print("wrote assets/mascot.svg and the copy in Mascot.swift")


if __name__ == "__main__":
    main()
