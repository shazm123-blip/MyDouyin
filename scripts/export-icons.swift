// Run scripts/build-ios-icon.sh on macOS after replacing the full-bleed iOS master.
import AppKit

let apple = "apple/MyDouyinApp/Resources/Assets.xcassets/AppIcon.appiconset"
let android = "tv/android/app/src/main/res"
let master = try Data(contentsOf: URL(fileURLWithPath: "\(apple)/AppIcon-iOS.png"))
guard let source = NSBitmapImageRep(data: master), source.pixelsWide == 1024,
      source.pixelsHigh == 1024, !source.hasAlpha, let image = source.cgImage else {
    fatalError("Expected opaque 1024 × 1024 RGB app artwork")
}

func export(_ path: String, size: Int, banner: Bool = false, inset: CGFloat = 0) throws {
    let width = CGFloat(size)
    let height = banner ? width * 9 / 16 : width
    let ctx = CGContext(data: nil, width: size, height: Int(height), bitsPerComponent: 8,
                        bytesPerRow: 0, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                        bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
    ctx.interpolationQuality = .high
    let bounds = CGRect(x: 0, y: 0, width: width, height: height)
    var tile = bounds.insetBy(dx: width * inset, dy: width * inset)
    if banner {
        let gradient = CGGradient(colorsSpace: ctx.colorSpace,
            colors: [CGColor(red: 0.36, green: 0.075, blue: 0.045, alpha: 1),
                     CGColor(red: 0.09, green: 0.025, blue: 0.045, alpha: 1)] as CFArray,
            locations: nil)!
        ctx.drawLinearGradient(gradient, start: CGPoint(x: 0, y: height),
                               end: CGPoint(x: width, y: 0), options: [])
        tile = CGRect(x: 54, y: 80, width: 200, height: 200)
        NSGraphicsContext.saveGraphicsState()
        NSGraphicsContext.current = NSGraphicsContext(cgContext: ctx, flipped: false)
        func label(_ text: String, y: CGFloat, font: NSFont, color: NSColor) {
            (text as NSString).draw(at: CGPoint(x: 288, y: y),
                withAttributes: [.font: font, .foregroundColor: color])
        }
        label("MyMedia", y: 168, font: .systemFont(ofSize: 64, weight: .bold), color: .white)
        label("TV", y: 120, font: .systemFont(ofSize: 36, weight: .semibold),
              color: NSColor(srgbRed: 1, green: 0.69, blue: 0.36, alpha: 1))
        NSGraphicsContext.restoreGraphicsState()
    }
    let radius = tile.width * 0.223
    ctx.addPath(CGPath(roundedRect: tile, cornerWidth: radius, cornerHeight: radius, transform: nil))
    ctx.clip()
    ctx.draw(image, in: tile)
    let bitmap = NSBitmapImageRep(cgImage: ctx.makeImage()!)
    try bitmap.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: path))
}

func exportAdaptiveForeground(_ path: String, size: Int, inset: CGFloat) throws {
    let dim = CGFloat(size)
    let colorSpace = CGColorSpace(name: CGColorSpace.sRGB)!
    let ctx = CGContext(data: nil, width: size, height: size, bitsPerComponent: 8,
                        bytesPerRow: 0, space: colorSpace,
                        bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)!
    ctx.interpolationQuality = .high

    // Render scaled master artwork into an offscreen buffer, then apply a smooth radial edge
    // mask so the artwork feathers seamlessly into drawable/ic_launcher_background without a
    // hard inner rounded-square seam inside circular or squircle launcher masks.
    let tile = CGRect(x: 0, y: 0, width: dim, height: dim).insetBy(dx: dim * inset, dy: dim * inset)
    let maskCtx = CGContext(data: nil, width: size, height: size, bitsPerComponent: 8,
                            bytesPerRow: 0, space: CGColorSpaceCreateDeviceGray(),
                            bitmapInfo: CGImageAlphaInfo.none.rawValue)!
    maskCtx.setFillColor(gray: 0, alpha: 1)
    maskCtx.fill(CGRect(x: 0, y: 0, width: dim, height: dim))
    let center = CGPoint(x: dim / 2, y: dim / 2)
    let innerR = tile.width * 0.42
    let outerR = tile.width * 0.56
    let maskGrad = CGGradient(colorsSpace: CGColorSpaceCreateDeviceGray(),
                              colors: [CGColor(gray: 1, alpha: 1),
                                       CGColor(gray: 1, alpha: 1),
                                       CGColor(gray: 0, alpha: 1)] as CFArray,
                              locations: [0, innerR / outerR, 1])!
    maskCtx.drawRadialGradient(maskGrad, startCenter: center, startRadius: 0,
                               endCenter: center, endRadius: outerR, options: [])
    if let maskImg = maskCtx.makeImage() {
        ctx.clip(to: CGRect(x: 0, y: 0, width: dim, height: dim), mask: maskImg)
    }
    ctx.draw(image, in: tile)
    let bitmap = NSBitmapImageRep(cgImage: ctx.makeImage()!)
    try bitmap.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: path))
}

try master.write(to: URL(fileURLWithPath: "ios/MyDouyin/Resources/Assets.xcassets/AppIcon.appiconset/AppIcon.png"))
for size in [16, 32, 64, 128, 256, 512, 1024] {
    try export("\(apple)/AppIcon-mac-\(size).png", size: size, inset: 0.09)
}
try export("resources/icon.png", size: 1024, inset: 0.09)
try export("internal/app/tray.png", size: 32)
try export("internal/webclient/static/icon.png", size: 128)
try export("internal/companiond/webui/icon.png", size: 128)
try export("docs/mymedia-icon.png", size: 256)
for (density, size) in [("mdpi", 48), ("hdpi", 72), ("xhdpi", 96), ("xxhdpi", 144), ("xxxhdpi", 192)] {
    try export("\(android)/mipmap-\(density)/ic_launcher.png", size: size)
}
// Center the play symbol inside the 66dp adaptive safe zone and feather edges into ic_launcher_background.
try exportAdaptiveForeground("\(android)/drawable-xxxhdpi/ic_launcher_foreground.png", size: 432, inset: 0.185)
try export("\(android)/drawable-xhdpi/tv_banner.png", size: 640, banner: true)
