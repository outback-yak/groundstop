import AppKit
import SwiftUI

/// Groundstop's yak: Outback Yak's yak in a pilot's cap, with the sun over the
/// ground line for a badge. The drawing is assets/mascot.svg; this is a copy of
/// it, kept in the source so that the app needs no file beside it.
enum MascotArt {
    static let svg = """
<svg xmlns="http://www.w3.org/2000/svg" width="512" height="512" viewBox="0 0 512 512" role="img" aria-label="Groundstop's yak, in a pilot's cap">
  <title>Groundstop's yak</title>
  <!-- horns: out from under the cap, then up, round at the tip -->
  <path d="M176 238C118 240 84 210 86 150C87 132 94 119 103 113C110 110 115 115 113 122C106 148 114 188 172 206Z" fill="#E0CFAE"/>
  <path transform="matrix(-1 0 0 1 512 0)" d="M176 238C118 240 84 210 86 150C87 132 94 119 103 113C110 110 115 115 113 122C106 148 114 188 172 206Z" fill="#E0CFAE"/>
  <!-- ears -->
  <path d="M152 266C122 254 94 258 76 276C71 281 72 286 77 290C98 304 128 302 154 290Z" fill="#47291A"/>
  <path transform="matrix(-1 0 0 1 512 0)" d="M152 266C122 254 94 258 76 276C71 281 72 286 77 290C98 304 128 302 154 290Z" fill="#47291A"/>
  <!-- the head, its shaggy hair ending in round locks -->
  <path d="M140 300C136 230 190 196 256 196C322 196 376 230 372 300C370 350 366 392 352 424Q340 452 316 438Q300 466 278 448Q256 474 234 448Q212 466 196 438Q172 452 160 424C146 392 142 350 140 300Z" fill="#5E3A25"/>
  <!-- the fringe -->
  <path d="M164 244L348 244L350 262Q344 294 318 280Q300 302 278 284Q256 306 234 284Q212 302 194 280Q168 294 162 262Z" fill="#80522F"/>
  <!-- eyes -->
  <circle cx="204" cy="316" r="12.5" fill="#1B120C"/>
  <circle cx="308" cy="316" r="12.5" fill="#1B120C"/>
  <circle cx="199.5" cy="311.5" r="4.2" fill="#FFFFFF"/>
  <circle cx="303.5" cy="311.5" r="4.2" fill="#FFFFFF"/>
  <!-- muzzle -->
  <path d="M194 374C194 338 224 328 256 328C288 328 318 338 318 374C318 408 292 424 256 424C220 424 194 408 194 374Z" fill="#EFE3CD"/>
  <ellipse cx="236" cy="364" rx="6.5" ry="9" transform="rotate(-14 236 364)" fill="#1B120C"/>
  <ellipse cx="276" cy="364" rx="6.5" ry="9" transform="rotate(14 276 364)" fill="#1B120C"/>
  <path d="M240 396Q256 406 272 396" fill="none" stroke="#8A6E58" stroke-width="4.5" stroke-linecap="round"/>
  <!-- the cap, a little to one side -->
  <g transform="rotate(-5 256 200)">
    <path d="M148 160C148 124 200 108 256 108C312 108 364 124 364 160C364 178 350 190 338 206L174 206C162 190 148 178 148 160Z" fill="#F8F4EB"/>
    <path d="M152 170C192 190 320 190 360 170C356 182 348 192 338 206L174 206C164 192 156 182 152 170Z" fill="#E2D9C7"/>
    <path d="M172 202L340 202L342 230C300 238 212 238 170 230Z" fill="#1D2846"/>
    <path d="M176 220C214 227 298 227 336 220" fill="none" stroke="#E7B93C" stroke-width="3.5" stroke-linecap="round"/>
    <path d="M166 228C212 240 300 240 346 228C356 240 352 254 336 258C296 268 216 268 176 258C160 254 156 240 166 228Z" fill="#121214"/>
    <!-- the badge: wings, and the sun over the ground line -->
    <path d="M238 158C222 146 200 143 184 150C196 164 220 171 238 168Z" fill="#E7B93C"/>
    <path transform="matrix(-1 0 0 1 512 0)" d="M238 158C222 146 200 143 184 150C196 164 220 171 238 168Z" fill="#E7B93C"/>
    <circle cx="256" cy="160" r="17" fill="#1D2846"/>
    <circle cx="256" cy="156" r="7" fill="#FFCC00"/>
    <rect x="245" y="165" width="22" height="3.5" rx="1" fill="#ECE8DF"/>
  </g>
</svg>
"""

    static let image: NSImage? = NSImage(data: Data(svg.utf8))
}

/// The yak, at a size. In front of the sun when asked: the cap and the horns
/// are dark, and the sun gives them something to stand against at night.
struct Mascot: View {
    var size: CGFloat = 120
    var sun = true

    var body: some View {
        ZStack {
            if sun {
                Circle()
                    .fill(RadialGradient(colors: [Theme.sun, Theme.sun.opacity(0.82)], center: .center, startRadius: 0, endRadius: size * 0.5))
                    .frame(width: size * 0.86, height: size * 0.86)
                    .shadow(color: Theme.sun.opacity(0.45), radius: size * 0.18)
                    .offset(y: -size * 0.04)
            }
            if let image = MascotArt.image {
                Image(nsImage: image).resizable().interpolation(.high).frame(width: size, height: size)
            }
        }
        .frame(width: size, height: size)
        .accessibilityLabel("Groundstop's yak, in a pilot's cap")
    }
}
