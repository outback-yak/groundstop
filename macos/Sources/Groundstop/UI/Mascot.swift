import AppKit
import SwiftUI

/// Groundstop's yak: Outback Yak's yak in a pilot's cap, with the sun over the
/// ground line for a badge. The drawing is assets/mascot.svg; this is a copy of
/// it, kept in the source so that the app needs no file beside it.
enum MascotArt {
    static let svg = """
<svg xmlns="http://www.w3.org/2000/svg" width="512" height="512" viewBox="0 0 512 512" role="img" aria-label="Groundstop's yak, in a pilot's cap">
  <title>Groundstop's yak</title>
  <!-- horns -->
  <g fill="#2C3B66" stroke="#6F7FB3" stroke-opacity="0.45" stroke-width="2.5" stroke-linejoin="round">
    <path d="M150 232 C104 226 70 176 88 104 C102 152 132 184 184 190 Z"/>
    <path d="M362 232 C408 226 442 176 424 104 C410 152 380 184 328 190 Z"/>
  </g>
  <!-- ears -->
  <g>
    <path d="M132 268 C88 244 52 252 36 274 C58 306 104 308 138 294 Z" fill="#9A5222"/>
    <path d="M118 272 C92 262 70 266 58 276 C76 292 100 292 122 286 Z" fill="#6E3716"/>
    <path d="M380 268 C424 244 460 252 476 274 C454 306 408 308 374 294 Z" fill="#9A5222"/>
    <path d="M394 272 C420 262 442 266 454 276 C436 292 412 292 390 286 Z" fill="#6E3716"/>
  </g>
  <!-- the shaggy head -->
  <path fill="#C46A2B" d="M108 300 C104 214 176 168 256 168 C336 168 408 214 404 300 C402 340 392 372 376 398 Q372 378 364 366 Q362 404 344 430 Q340 404 330 392 Q324 436 300 462 Q298 432 288 420 Q276 452 256 478 Q236 452 224 420 Q214 432 212 462 Q188 436 182 392 Q172 404 168 430 Q150 404 148 366 Q140 378 136 398 C120 372 110 340 108 300 Z"/>
  <!-- darker fur at the sides -->
  <path fill="#A85722" d="M108 300 C110 340 120 372 136 398 Q140 378 148 366 Q150 404 168 430 Q172 404 182 392 C160 370 146 336 148 296 C134 300 120 302 108 300 Z"/>
  <path fill="#A85722" d="M404 300 C402 340 392 372 376 398 Q372 378 364 366 Q362 404 344 430 Q340 404 330 392 C352 370 366 336 364 296 C378 300 392 302 404 300 Z"/>
  <!-- the fringe under the cap -->
  <path fill="#D9812F" d="M150 250 Q170 236 196 244 Q186 266 172 282 Q176 262 150 250 Z M196 244 Q222 232 250 244 Q238 270 220 290 Q224 262 196 244 Z M250 244 Q280 232 308 242 Q300 270 280 292 Q278 262 250 244 Z M308 242 Q336 236 362 250 Q340 262 338 284 Q322 266 308 242 Z"/>
  <!-- tufts that escape the cap at the sides -->
  <path fill="#D9812F" d="M144 256 Q122 266 112 294 Q132 284 150 290 Z M368 256 Q390 266 400 294 Q380 284 362 290 Z"/>
  <!-- eyes -->
  <circle cx="204" cy="322" r="14" fill="#15130F"/>
  <circle cx="308" cy="322" r="14" fill="#15130F"/>
  <circle cx="199" cy="317" r="4.5" fill="#fff"/>
  <circle cx="303" cy="317" r="4.5" fill="#fff"/>
  <!-- muzzle -->
  <ellipse cx="256" cy="378" rx="64" ry="54" fill="#F6ECD9"/>
  <path d="M234 350 Q256 340 278 350 Q274 372 256 376 Q238 372 234 350 Z" fill="#1F2A44"/>
  <path d="M256 376 V390 M256 390 Q247 402 234 397 M256 390 Q265 402 278 397" fill="none" stroke="#1F2A44" stroke-width="5.5" stroke-linecap="round"/>
  <!-- the pilot's cap: crown, band, visor -->
  <path d="M134 200 C122 118 190 86 256 86 C322 86 390 118 378 200 L372 224 Q256 248 140 224 Z" fill="#2A2724" stroke="#6B655D" stroke-opacity="0.55" stroke-width="2.5"/>
  <path d="M166 128 C192 108 224 100 256 100" fill="none" stroke="#4A4540" stroke-width="5" stroke-linecap="round"/>
  <path d="M136 190 Q256 214 376 190 L372 224 Q256 250 140 224 Z" fill="#100F0E"/>
  <path d="M136 190 Q256 214 376 190" fill="none" stroke="#E7B93C" stroke-width="4"/>
  <path d="M146 222 Q256 248 366 222 Q384 252 346 262 Q256 284 166 262 Q128 252 146 222 Z" fill="#0B0A09" stroke="#5A554E" stroke-opacity="0.5" stroke-width="2"/>
  <path d="M170 240 Q256 262 342 240" fill="none" stroke="#4A4640" stroke-width="3" stroke-linecap="round"/>
  <!-- the badge: wings, and the sun over the ground line -->
  <g fill="#E7B93C">
    <path d="M226 148 Q196 136 168 142 Q184 150 196 152 Q184 156 176 158 Q200 164 228 158 Z"/>
    <path d="M286 148 Q316 136 344 142 Q328 150 316 152 Q328 156 336 158 Q312 164 284 158 Z"/>
  </g>
  <circle cx="256" cy="150" r="30" fill="#100F0E" stroke="#E7B93C" stroke-width="3"/>
  <circle cx="256" cy="144" r="13" fill="#FFCC00"/>
  <rect x="237" y="161" width="38" height="5.5" fill="#ECE8DF"/>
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
