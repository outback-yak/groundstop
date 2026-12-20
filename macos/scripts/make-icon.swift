// Draws the app's icon set: the mark (assets/mark.svg) in the shape macOS
// icons have, at every size an .icns holds.
//
//   swift scripts/make-icon.swift <folder.iconset>
import AppKit

let out = CommandLine.arguments.count > 1 ? CommandLine.arguments[1] : "AppIcon.iconset"
try? FileManager.default.createDirectory(atPath: out, withIntermediateDirectories: true)

func color(_ hex: UInt32) -> CGColor {
    CGColor(red: CGFloat((hex >> 16) & 0xFF) / 255, green: CGFloat((hex >> 8) & 0xFF) / 255, blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
}

func draw(_ pixels: Int) -> Data? {
    guard let rep = NSBitmapImageRep(
        bitmapDataPlanes: nil, pixelsWide: pixels, pixelsHigh: pixels, bitsPerSample: 8, samplesPerPixel: 4,
        hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0),
        let context = NSGraphicsContext(bitmapImageRep: rep)?.cgContext else { return nil }
    let size = CGFloat(pixels)
    // The icon's body is 824 of 1024 points across, with the corners macOS icons have.
    let body = size * 824 / 1024
    let origin = (size - body) / 2
    let rect = CGRect(x: origin, y: origin, width: body, height: body)
    context.addPath(CGPath(roundedRect: rect, cornerWidth: body * 0.225, cornerHeight: body * 0.225, transform: nil))
    context.setFillColor(color(0x100F0E))
    context.fillPath()
    // The mark's own 64-unit grid, with y counted from the top.
    let u = body / 64
    func y(_ top: CGFloat, _ height: CGFloat) -> CGFloat { origin + body - (top + height) * u }
    context.setFillColor(color(0xFFCC00))
    context.fillEllipse(in: CGRect(x: origin + 18 * u, y: y(12.5, 28), width: 28 * u, height: 28 * u))
    context.setFillColor(color(0xECE8DF))
    context.fill(CGRect(x: origin + 9 * u, y: y(43.5, 6.5), width: 46 * u, height: 6.5 * u))
    return rep.representation(using: .png, properties: [:])
}

for (points, scale) in [(16, 1), (16, 2), (32, 1), (32, 2), (128, 1), (128, 2), (256, 1), (256, 2), (512, 1), (512, 2)] {
    let name = scale == 1 ? "icon_\(points)x\(points).png" : "icon_\(points)x\(points)@2x.png"
    try draw(points * scale)?.write(to: URL(fileURLWithPath: out + "/" + name))
}
