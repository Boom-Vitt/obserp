// Run from the repository root: swift packaging/macos/render-background.swift
import AppKit
import CoreText

let root = URL(fileURLWithPath: FileManager.default.currentDirectoryPath)
let output = root.appendingPathComponent("packaging/macos")
let fontURL = root.appendingPathComponent("packaging/fonts/IBMPlexSansThai-Regular.ttf")
var fontError: Unmanaged<CFError>?
guard CTFontManagerRegisterFontsForURL(fontURL as CFURL, .process, &fontError),
      let font = NSFont(name: "IBMPlexSansThai-Regular", size: 21),
      let wordmark = NSImage(contentsOf: root.appendingPathComponent("packaging/brand/obserp-wordmark.png")) else {
    fatalError("Cannot load the bundled Thai font or obserp wordmark")
}

for scale in [1, 2] {
    let bitmap = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: 640 * scale,
        pixelsHigh: 400 * scale, bitsPerSample: 8, samplesPerPixel: 4,
        hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB,
        bytesPerRow: 0, bitsPerPixel: 0)!
    bitmap.size = NSSize(width: 640, height: 400)
    NSGraphicsContext.saveGraphicsState()
    let context = NSGraphicsContext(bitmapImageRep: bitmap)!
    context.cgContext.translateBy(x: 0, y: 400)
    context.cgContext.scaleBy(x: 1, y: -1)
    NSGraphicsContext.current = NSGraphicsContext(cgContext: context.cgContext, flipped: true)

    let navy = NSColor(srgbRed: 11/255, green: 18/255, blue: 34/255, alpha: 1)
    navy.setFill()
    NSRect(x: 0, y: 0, width: 640, height: 116).fill()
    NSGradient(starting: NSColor(srgbRed: 0.96, green: 0.97, blue: 0.99, alpha: 1),
        ending: NSColor(srgbRed: 0.88, green: 0.92, blue: 0.96, alpha: 1))!
        .draw(in: NSRect(x: 0, y: 116, width: 640, height: 284), angle: 90)
    wordmark.draw(in: NSRect(x: 230, y: 32, width: 180, height: 64),
        from: .zero, operation: .sourceOver, fraction: 1, respectFlipped: true,
        hints: [.interpolation: NSImageInterpolation.high])

    let arrow = NSBezierPath()
    arrow.move(to: NSPoint(x: 278, y: 220))
    arrow.line(to: NSPoint(x: 362, y: 220))
    arrow.move(to: NSPoint(x: 350, y: 208))
    arrow.line(to: NSPoint(x: 362, y: 220))
    arrow.line(to: NSPoint(x: 350, y: 232))
    arrow.lineWidth = 2
    arrow.lineCapStyle = .round
    arrow.lineJoinStyle = .round
    NSColor(srgbRed: 0.36, green: 0.45, blue: 0.54, alpha: 1).setStroke()
    arrow.stroke()

    let paragraph = NSMutableParagraphStyle()
    paragraph.alignment = .center
    // AppKit/CoreText shapes the Thai clusters before rasterizing either scale.
    for (text, y, size, color) in [
        ("ลาก obserp ไปที่ Applications", 318.0, 21.0, navy),
        ("Drag obserp to Applications", 352.0, 16.0, NSColor(srgbRed: 0.30, green: 0.36, blue: 0.44, alpha: 1))
    ] {
        (text as NSString).draw(in: NSRect(x: 32, y: y, width: 576, height: 36),
            withAttributes: [.font: NSFont(descriptor: font.fontDescriptor, size: size)!,
                .foregroundColor: color, .paragraphStyle: paragraph])
    }
    NSGraphicsContext.restoreGraphicsState()
    precondition(bitmap.colorAt(x: 320 * scale, y: 220 * scale)!
        .usingColorSpace(.sRGB)!.redComponent < 0.7, "Arrow must stay centered at both scales")
    let suffix = scale == 1 ? "" : "@2x"
    try bitmap.representation(using: .png, properties: [:])!
        .write(to: output.appendingPathComponent("dmg-background\(suffix).png"))
}
// tiffutil validates the 1x/2x pair and writes explicit 72/144 DPI for Finder.
let tiff = Process()
tiff.executableURL = URL(fileURLWithPath: "/usr/bin/tiffutil")
tiff.arguments = ["-cathidpicheck", "dmg-background.png", "dmg-background@2x.png",
    "-out", "dmg-background.tiff"]
tiff.currentDirectoryURL = output
try tiff.run()
tiff.waitUntilExit()
precondition(tiff.terminationStatus == 0, "Cannot assemble the Retina background")
