import AppKit
import Foundation

let root = URL(fileURLWithPath: CommandLine.arguments[1], isDirectory: true)
let manifest = try JSONSerialization.jsonObject(with: Data(contentsOf: root.appendingPathComponent("fixtures.json"))) as! [[String: Any]]
for fixture in manifest {
    let width = 1000, height = 1200
    let bitmap = NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: width, pixelsHigh: height, bitsPerSample: 8, samplesPerPixel: 4, hasAlpha: true, isPlanar: false, colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0)!
    NSGraphicsContext.saveGraphicsState()
    NSGraphicsContext.current = NSGraphicsContext(bitmapImageRep: bitmap)
    NSColor.white.setFill()
    NSBezierPath(rect: NSRect(x: 0, y: 0, width: width, height: height)).fill()
    let styled = fixture["style"] as! String == "synthetic-handwriting"
    let font = NSFont(name: styled ? "Sathu" : "Thonburi", size: styled ? 37 : 36)!
    for (index, line) in (fixture["lines"] as! [String]).enumerated() {
        let context = NSGraphicsContext.current!.cgContext
        context.saveGState()
        let baseline = CGFloat(height - 100 - index * 75)
        if styled {
            context.translateBy(x: 70, y: baseline)
            context.rotate(by: CGFloat(index % 3 - 1) * 0.009)
            context.concatenate(CGAffineTransform(a: 1, b: 0, c: 0.11, d: 1, tx: 0, ty: 0))
        }
        let point = styled ? NSPoint(x: 0, y: 0) : NSPoint(x: 70, y: baseline)
        line.draw(at: point, withAttributes: [.font: font, .foregroundColor: NSColor.black])
        context.restoreGState()
    }
    NSGraphicsContext.restoreGraphicsState()
    let data = bitmap.representation(using: .png, properties: [:])!
    try data.write(to: root.appendingPathComponent(fixture["file"] as! String))
}
