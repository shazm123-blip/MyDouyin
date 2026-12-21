// Run scripts/build-ios-icon.sh on macOS after replacing the full-bleed iOS master.
import AppKit
import Foundation

let apple = "apple/MyDouyinApp/Resources/Assets.xcassets/AppIcon.appiconset"
let android = "tv/android/app/src/main/res"
let master = try Data(contentsOf: URL(fileURLWithPath: "\(apple)/AppIcon-iOS.png"))
guard let source = NSBitmapImageRep(data: master), source.pixelsWide == 1024,
      source.pixelsHigh == 1024, !source.hasAlpha, let image = source.cgImage else {
    fatalError("Expected opaque 1024 × 1024 RGB app artwork")
}

func findExecutable(_ name: String, fallbacks: [String]) -> String? {
    let fm = FileManager.default
    if let pathEnv = ProcessInfo.processInfo.environment["PATH"] {
        for dir in pathEnv.split(separator: ":") {
            let candidate = "\(dir)/\(name)"
            if fm.isExecutableFile(atPath: candidate) {
                return candidate
            }
        }
    }
    for candidate in fallbacks where fm.isExecutableFile(atPath: candidate) {
        return candidate
    }
    return nil
}

func writePNG(_ cgImage: CGImage, to path: String) throws {
    let bitmap = NSBitmapImageRep(cgImage: cgImage)
    try bitmap.representation(using: .png, properties: [:])!.write(to: URL(fileURLWithPath: path))
}

func writeJPEG(_ cgImage: CGImage, to path: String, quality: CGFloat = 0.92) throws {
    let bitmap = NSBitmapImageRep(cgImage: cgImage)
    guard let data = bitmap.representation(using: .jpeg, properties: [.compressionFactor: quality]) else {
        throw NSError(
            domain: "export-icons",
            code: 2,
            userInfo: [NSLocalizedDescriptionKey: "JPEG encoding failed for \(path)"]
        )
    }
    try data.write(to: URL(fileURLWithPath: path))
}

func writeWebP(_ cgImage: CGImage, to path: String, quality: Int = 90) throws {
    let fm = FileManager.default
    let tmpPNG = fm.temporaryDirectory.appendingPathComponent("mydouyin-icon-\(UUID().uuidString).png")
    defer { try? fm.removeItem(at: tmpPNG) }
    try writePNG(cgImage, to: tmpPNG.path)

    let proc = Process()
    if let cwebp = findExecutable("cwebp", fallbacks: ["/opt/homebrew/bin/cwebp", "/usr/local/bin/cwebp"]) {
        proc.executableURL = URL(fileURLWithPath: cwebp)
        proc.arguments = ["-quiet", "-q", "\(quality)", "-m", "6", tmpPNG.path, "-o", path]
    } else if let ffmpeg = findExecutable("ffmpeg", fallbacks: ["/opt/homebrew/bin/ffmpeg", "/usr/local/bin/ffmpeg"]) {
        proc.executableURL = URL(fileURLWithPath: ffmpeg)
        proc.arguments = ["-y", "-v", "error", "-i", tmpPNG.path, "-quality", "\(quality)", path]
    } else {
        throw NSError(
            domain: "export-icons",
            code: 1,
            userInfo: [NSLocalizedDescriptionKey: "cwebp (or ffmpeg) is required to export Android WebP icons (e.g. brew install webp)"]
        )
    }
    try proc.run()
    proc.waitUntilExit()
    if proc.terminationStatus != 0 {
        throw NSError(
            domain: "export-icons",
            code: Int(proc.terminationStatus),
            userInfo: [NSLocalizedDescriptionKey: "WebP encoding failed for \(path) (exit \(proc.terminationStatus))"]
        )
    }
}

func writeImage(_ cgImage: CGImage, to path: String) throws {
    if path.lowercased().hasSuffix(".webp") {
        try writeWebP(cgImage, to: path)
    } else {
        try writePNG(cgImage, to: path)
    }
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
    try writeImage(ctx.makeImage()!, to: path)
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
    try writeImage(ctx.makeImage()!, to: path)
}

func exportOpaqueSquareJPEG(_ path: String, size: Int, quality: CGFloat = 0.92) throws {
    let dim = CGFloat(size)
    let ctx = CGContext(data: nil, width: size, height: size, bitsPerComponent: 8,
                        bytesPerRow: 0, space: CGColorSpace(name: CGColorSpace.sRGB)!,
                        bitmapInfo: CGImageAlphaInfo.noneSkipLast.rawValue)!
    ctx.interpolationQuality = .high
    ctx.draw(image, in: CGRect(x: 0, y: 0, width: dim, height: dim))
    try writeJPEG(ctx.makeImage()!, to: path, quality: quality)
}

for size in [120, 152, 167, 180] {
    try exportOpaqueSquareJPEG("\(apple)/AppIcon-iOS-\(size).jpg", size: size, quality: 0.92)
}
for size in [16, 32, 64, 128, 256, 512, 1024] {
    try export("\(apple)/AppIcon-mac-\(size).png", size: size, inset: 0.09)
}
// Android TV targets minSdk 28 (adaptive icon via mipmap-anydpi-v26/ic_launcher.xml) and ships WebP drawables.
// Center the play symbol inside the 66dp adaptive safe zone and feather edges into ic_launcher_background.
try exportAdaptiveForeground("\(android)/drawable-xxxhdpi/ic_launcher_foreground.webp", size: 432, inset: 0.185)
try export("\(android)/drawable-xhdpi/tv_banner.webp", size: 640, banner: true)
